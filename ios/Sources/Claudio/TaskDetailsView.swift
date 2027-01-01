import SwiftUI
import ClaudioCore
import os

private let holdLog = Logger(subsystem: "Claudio", category: "TaskHold")

/// The one screen for a single task, wherever it is opened: a sheet over the app graph
/// (TaskDetailsSheet), or pushed in the Inbox (a draft, a task with open questions) and the
/// Completed list (a done task, a task push). What it shows comes from TaskDetailsLayout,
/// so the context only hides what makes no sense there.
struct TaskDetailsView: View {
    @Environment(InboxStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    @Environment(\.scenePhase) private var scenePhase
    @Environment(\.openURL) private var openURL
    @Environment(\.screenPresentation) private var screenPresentation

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

    /// The title and prompt fields, and the server's version they started from.
    @State private var edit = TaskEdit()
    @State private var loadedTaskID: Int64?
    /// The server `edit` was loaded from: its task ids mean something else on another one.
    @State private var loadedServer: URL?
    @State private var busy = false
    @State private var saving = false
    /// The task is being moved to another app.
    @State private var moving = false
    @State private var errorMessage: String?
    /// What agents notified about this task, as last fetched.
    @State private var notifications: [TaskNotification] = []
    /// The checks the task's agent ran, as last fetched.
    @State private var checks: [TaskCheck] = []
    /// Claudio's install link was tapped while this screen is a sheet.
    @State private var closeToInstall = false
    /// The task as it was when Delete was asked for, until the user answers.
    @State private var deletingTask: ClaudioTask?
    /// The action waiting for the user's confirmation.
    @State private var confirming: PendingAction?
    @State private var showingFollowUp = false
    /// Bumped to scroll the form to its top.
    @State private var scrollsToTop = 0
    /// The Summary section's "Technical details" accordion (worktree, plan, tmux session):
    /// collapsed by default, since these are rarely needed.
    @State private var showsTechnicalDetails = false
    /// Names this editor's hold on the server.
    @State private var holder = UUID().uuidString
    /// Which editable field has the keyboard.
    @FocusState private var focusedField: EditField?
    /// A field's mic is recording into it; the field gives up its focus meanwhile.
    @State private var dictatingTitle = false
    @State private var dictatingPrompt = false
    /// The floating action bar's height with its padding, reserved below the last row.
    @State private var floatingBarHeight: CGFloat = 66
    /// Repeats the hold every TaskHold.heartbeatInterval; set exactly while this editor holds
    /// the task on the server.
    @State private var heartbeat: Task<Void, Never>?
    /// The release, or the heartbeat that was replaced; the next hold waits for it, so they reach
    /// the server in order.
    @State private var releasing: Task<Void, Never>?
    /// The hold call under way. It is never cut short: the server could still get it after the
    /// release or the action that follows it.
    @State private var holdCall: Task<Void, Error>?
    /// The server this editor's hold is on; a release is never sent to another one.
    @State private var holdServer: URL?
    /// When the user last typed, dictated, focused a field or came back to the app.
    @State private var lastInput = Date.now
    /// False once the screen is left, so a late focus or text change takes no hold.
    @State private var isShown = false
    /// The app is in the background. A copy, since the heartbeat outlives the view value whose
    /// scenePhase it would read.
    @State private var inBackground = false
    /// The server's message when it refused the hold: the task started.
    @State private var lockedMessage: String?
    /// No list has the task, and the server says it does not exist.
    @State private var isGone = false
    /// No list has the task, and the server answered without giving it (a server too old for
    /// one task). `lookupFailed` also covers an unreachable one.
    @State private var lookupRefused = false
    @State private var lookupFailed = false

    /// An action and the task as it was when the user picked it, so that the server refuses
    /// the answer when the task changed while the dialog was open.
    private struct PendingAction {
        var action: TaskAction
        var task: ClaudioTask
    }

    private struct FetchKey: Equatable {
        var id: Int64
        var updates: Int
        var connected: Bool
        var server: URL
    }

    /// The form's first row, with the status.
    private static let topRowID = "top"

    private enum EditField: Hashable {
        case title, prompt
    }

    private var task: ClaudioTask? {
        listedTask ?? store.loadedTasks[taskID]
    }

    /// The task as a list has it.
    private var listedTask: ClaudioTask? {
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

    /// The app graph this screen loads and keeps current itself: the task's, unless it is the one
    /// behind the sheet. A task moved from there is in another.
    private var ownGraphApp: String? { context == .list || graphApp != app ? graphApp : nil }

    private var questions: [Question] {
        TaskDetails.openQuestions(forTask: taskID, in: store.open)
    }

    var body: some View {
        // A container, not a Group: a Group gives its modifiers to each branch, so every switch
        // between them would appear and disappear the screen again and drop its onChange history.
        ZStack {
            if let task {
                form(for: task)
            } else if !questions.isEmpty {
                // The task list has not caught up yet; its questions can still be answered.
                Form { questionsSection }
                    #if os(macOS)
                    .formStyle(.grouped)
                    #endif
            } else if edit.hasChanges, isGone || lookupFailed {
                Form { unsavedSection(why: isGone ? "This task was deleted." : "This task could not be loaded.") }
                    #if os(macOS)
                    .formStyle(.grouped)
                    #endif
            } else if isGone {
                ContentUnavailableView("This task was deleted", systemImage: "trash")
            } else if lookupRefused {
                ContentUnavailableView("Task not found", systemImage: "exclamationmark.triangle")
            } else {
                ProgressView()
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .navigationTitle(TaskDetails.navigationTitle(for: task, id: taskID, projectTitle: task.flatMap(store.projectTitle(for:))))
        #if os(iOS)
        .navigationBarTitleDisplayMode(.inline)
        #endif
        .statusToolbar()
        .unsentInput(busy || edit.hasChanges)
        .onAppear {
            isShown = true
            inBackground = scenePhase == .background
            syncFields()
            updateHold()
        }
        .onChange(of: task) {
            syncFields()
            // Holdable again, or here only now, with unsaved text. Not input: the idle clock runs on.
            updateHold()
        }
        .onChange(of: edit) { old, new in
            guard let id = loadedTaskID, loadedServer == store.serverURL else { return }
            store.keptEdits.update(from: old.hasChanges ? old : nil, to: new.hasChanges ? new : nil, for: id)
        }
        // Only the text in changed fields: following the server is not the user's input, and
        // must not keep the hold of an idle editor.
        .onChange(of: edit.changedFields.map(edit.text)) { userWasHere() }
        // Task ids mean something else on another server; its edits stay kept under its name.
        .onChange(of: store.serverURL) {
            endHold(release: false)
            focusedField = nil
            loadedTaskID = nil
            lockedMessage = nil
            edit = TaskEdit()
            notifications = []
            checks = []
            closeToInstall = false
            forgetLookup()
        }
        .onChange(of: taskID) {
            notifications = []
            checks = []
            closeToInstall = false
            forgetLookup()
        }
        .task(id: FetchKey(
            id: taskID,
            updates: store.taskUpdates[taskID, default: 0],
            connected: store.connected,
            server: store.serverURL
        )) {
            async let notified: Void = loadNotifications()
            async let checked: Void = loadChecks()
            _ = await (notified, checked)
        }
        // Cancelled or deleted elsewhere: no list has the task any more.
        .task(id: MissingTaskKey(
            id: taskID,
            missing: listedTask == nil,
            loaded: store.loadedTasks[taskID] != nil,
            connected: store.connected,
            server: store.serverURL
        )) {
            await loadMissingTask()
        }
        .onChange(of: task?.actions) {
            // Kept, the question would reopen by itself once the action is offered again.
            if let pending = confirming, task?.actions.contains(pending.action) != true { confirming = nil }
        }
        .onChange(of: task?.status, initial: true) {
            // A push can open this before the task loads, so mark once it shows as done.
            if let status = task?.status, SeenTasks.shouldMark(status: status) { store.markSeen(taskID) }
        }
        .onChange(of: focusedField) { previous, _ in
            // Text typed back to what it was leaves its field behind the server until now.
            if previous != nil, let task, task.id == loadedTaskID { edit.follow(task) }
            userWasHere()
        }
        .onChange(of: dictatingTitle || dictatingPrompt) { userWasHere() }
        .onChange(of: scenePhase) {
            inBackground = scenePhase == .background
            switch scenePhase {
            case .active:
                // The lease may have lapsed meanwhile, so hold again before the next Save.
                if let beat = heartbeat {
                    beat.cancel()
                    releasing = beat
                    heartbeat = nil
                }
                userWasHere()
            case .background where !edit.hasChanges:
                focusedField = nil
                endHold()
            default:
                break // unsaved text keeps its lease
            }
        }
        .onDisappear {
            isShown = false
            endHold()
        }
        #if os(macOS)
        .focusedSceneValue(\.focusedTask, menuActions)
        #endif
        .task(id: ownGraphApp) {
            // Outside the graph its app's graph may not be loaded yet; dependencies come from it.
            guard let app = ownGraphApp else { return }
            await store.loadGraphInBackground(app: app)
        }
        .watchesGraph(of: ownGraphApp, in: store)
    }

    @ViewBuilder
    private func form(for task: ClaudioTask) -> some View {
        let layout = TaskDetailsLayout(task: task, context: context)
        let graphTarget = layout.showsShowInGraph ? GraphFocusTarget(task: task) : nil
        ScrollViewReader { proxy in
            Form {
                ErrorSection(message: errorMessage)
                summarySection(for: task, layout: layout)
                if !questions.isEmpty {
                    questionsSection
                }
                detailsSection(for: task, editable: layout.isEditable)
                if layout.showsSummary, let summary = task.summary {
                    Section {
                        SelectableMarkdownView(source: summary)
                    } header: {
                        CopyableSectionHeader("Result", copyText: summary)
                    }
                }
                TaskVerificationSection(checks: checks)
                TaskNotificationsSection(notifications: notifications, closeToInstall: closeToInstall, open: openLink)
                FixProblemButton(task: task, onCreated: onFollowUpCreated)
                actionsSection(for: task, actions: layout.actions)
                // Connecting picks a task on the graph behind the sheet, which a moved task has left.
                dependenciesSection(for: task, showsDependsOn: layout.showsDependsOn && task.app == app)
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
            #if os(macOS)
            .formStyle(.grouped)
            #endif
            .onChange(of: scrollsToTop) {
                // Its bottom anchor: the list stops at its very top, above the section's header.
                withAnimation { proxy.scrollTo(Self.topRowID, anchor: .bottom) }
            }
        }
        .overlay(alignment: .bottom) {
            // Hidden while typing or dictating: it would ride up on the keyboard and cover the field.
            if layout.showsFloatingBar, focusedField == nil, !dictatingTitle, !dictatingPrompt {
                floatingActionBar(for: task, layout: layout, graphTarget: graphTarget)
            }
        }
        .dictationSubmit(
            label: "Save",
            canSendNow: layout.isEditable && focusedField != nil && edit.canSave(over: task),
            canSendAfterDictation: {
                guard let newest = self.task else { return false }
                return TaskDetailsLayout(task: newest, context: context).isEditable && edit.canSave(over: newest)
            },
            isSending: { busy },
            send: {
                guard let newest = self.task else { return }
                startSaving(for: newest)
            }
        )
        .followUpSheet(task: task, isPresented: $showingFollowUp)
    }

    /// "Show in Graph" and "Follow-up task", floating above the tab bar however far the form is scrolled.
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

    /// Where the task stands and where it runs, in one section. Status and app are the most
    /// important facts and sit together at the top; kind is shown small alongside them, since it
    /// rarely matters but should not take a tap to find. Runner and model are de-emphasized
    /// below; worktree, plan and tmux session (rarely needed) are hidden behind an accordion;
    /// the created/started/completed dates are the least important and sit at the bottom.
    private func summarySection(for task: ClaudioTask, layout: TaskDetailsLayout) -> some View {
        Section("Summary") {
            headerRow(for: task)
                .id(Self.topRowID)
            errorRows(for: task)
            runnerModelAndAccountRows(for: task)
            #if os(macOS)
            if layout.showsOpenInHerdr {
                OpenInHerdrButton(task: task)
            }
            #else
            if layout.showsOpenInVVTerm {
                OpenInVVTermButton(task: task)
            }
            #endif
            technicalDetailsDisclosure(for: task)
            timesRow(for: task)
        }
    }

    @ViewBuilder
    private func headerRow(for task: ClaudioTask) -> some View {
        let statusText = TaskStatusText.detailsPill(task.status == TaskHold.onHoldStatus ? TaskHold.onHoldStatus : task.badgeStatus)
        VStack(alignment: .leading, spacing: 8) {
            PillFlowLayout(spacing: 8) {
                StatusPill(text: statusText, color: taskStatusColor(task.badgeStatus))
                    .copyOnTap(CopyOnTap.text(for: statusText, field: .status, editable: false))
                ForcedTag(task: task)
                LoopTag(task: task)
                if TaskAppChange.isOffered(for: task) {
                    AwaitingOrchestratorTag(task: task)
                }
                Text(task.taskKind.rawValue)
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
                    .fixedSize()
                    .copyOnTap(CopyOnTap.text(for: task.taskKind.rawValue, field: .kind, editable: false))
            }
            if TaskAppChange.isOffered(for: task) {
                HStack(spacing: 8) {
                    TaskAppDropdown(task: task) { moveTask(task, to: $0) }
                        .font(.headline)
                        .disabled(busy)
                    if moving { ProgressView().controlSize(.small) }
                }
            } else {
                Text(task.app)
                    .font(.headline)
                    .lineLimit(1)
                    .copyOnTap(CopyOnTap.text(for: task.app, field: .app, editable: false))
            }
        }
    }

    @ViewBuilder
    private func errorRows(for task: ClaudioTask) -> some View {
        if let err = task.error, !err.isEmpty {
            HStack(alignment: .top, spacing: 6) {
                Label(err, systemImage: "xmark.octagon.fill")
                    .font(.callout)
                    .foregroundStyle(.red)
                    .textSelection(.enabled)
                    .copyOnTap(CopyOnTap.text(for: err, field: .error, editable: false))
                Spacer(minLength: 0)
                CopyButton(text: err, compact: true, name: "error")
            }
        }
        if let orchErr = task.orchestratorError, !orchErr.isEmpty {
            HStack(alignment: .top, spacing: 6) {
                Label(orchErr, systemImage: "exclamationmark.triangle")
                    .font(.caption)
                    .foregroundStyle(.orange)
                    .copyOnTap(CopyOnTap.text(for: orchErr, field: .orchestratorError, editable: false))
                Spacer(minLength: 0)
                CopyButton(text: orchErr, compact: true, name: "orchestrator error")
            }
        }
    }

    /// Runner, model and account, de-emphasized: the runner is almost always the same machine.
    private func runnerModelAndAccountRows(for task: ClaudioTask) -> some View {
        ForEach(TaskDetails.runtimeRows(for: task).filter { [.runner, .model, .account].contains($0.field) }, id: \.field) { row in
            LabeledContent(row.label, value: row.value)
                .font(.footnote)
                .copyOnTap(CopyOnTap.text(for: row.value, field: CopyOnTap.field(for: row.field), editable: false))
        }
    }

    /// Worktree, plan and tmux session, collapsed by default: rarely needed, so they are tucked
    /// behind an accordion instead of taking up room on their own.
    @ViewBuilder
    private func technicalDetailsDisclosure(for task: ClaudioTask) -> some View {
        let rows = TaskDetails.runtimeRows(for: task).filter { [.worktree, .plan, .tmux].contains($0.field) }
        if !rows.isEmpty {
            DisclosureGroup(isExpanded: $showsTechnicalDetails) {
                ForEach(rows, id: \.field) { row in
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
            } label: {
                HStack {
                    Text("Technical details")
                    Spacer()
                    Text(rows.map(\.label).joined(separator: " · "))
                        .font(.caption)
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                }
            }
        }
    }

    /// Created, started and completed: the least important facts, shown small at the bottom.
    @ViewBuilder
    private func timesRow(for task: ClaudioTask) -> some View {
        let times = TaskDetails.times(for: task)
        if !times.isEmpty {
            HStack(alignment: .top, spacing: 12) {
                ForEach(times, id: \.label) { time in
                    VStack(alignment: .leading, spacing: 2) {
                        Text(time.label)
                        Text(time.date, format: .relative(presentation: .named))
                    }
                    .copyOnTap(CopyOnTap.text(for: time.date))
                    if time.label != times.last?.label {
                        Spacer(minLength: 0)
                    }
                }
            }
            .font(.caption2)
            .foregroundStyle(.secondary)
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
            conflictSections(for: task)
            Section("Details") {
                TextField("Title", text: $edit.title)
                    .focused($focusedField, equals: .title)
                    .dictation($edit.title, isRecording: $dictatingTitle)
                TextField("Prompt", text: $edit.prompt, axis: .vertical)
                    .lineLimit(3...10)
                    .focused($focusedField, equals: .prompt)
                    .dictation($edit.prompt, isRecording: $dictatingPrompt)
                HStack {
                    Button(saving ? "Saving…" : "Save") {
                        startSaving(for: task)
                    }
                    .disabled(busy || !edit.canSave(over: task))
                    // Cancel also lets go of the hold, unless the open screen holds the task anyway.
                    if edit.hasChanges || (TaskHold.appliesWhileOpen(task) ? focusedField != nil : heartbeat != nil) {
                        Spacer()
                        Button("Cancel", role: .cancel) { cancelEdits(for: task) }
                            .disabled(busy)
                    }
                }
                .buttonStyle(.borderless)
                if edit.hasChanges {
                    Text("Not saved. Your text stays on this device until you save or cancel.")
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
            }
        } else {
            if edit.hasChanges {
                unsavedSection(why: lockedMessage ?? "This task can no longer be edited.")
            }
            Section {
                let trimmedTitle = task.title.trimmingCharacters(in: .whitespacesAndNewlines)
                if !trimmedTitle.isEmpty {
                    Text(trimmedTitle)
                        .font(.headline)
                        .textSelection(.enabled)
                        .copyOnTap(CopyOnTap.text(for: trimmedTitle, field: .title, editable: editable))
                }
                if !task.prompt.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                    SelectableMarkdownView(source: task.prompt)
                }
            } header: {
                CopyableSectionHeader("Details", copyText: task.prompt, name: "prompt")
            }
        }
    }

    /// One section per field that another device changed since this edit began.
    private func conflictSections(for task: ClaudioTask) -> some View {
        ForEach(edit.conflicts(with: task)) { conflict in
            Section("\(conflict.field.label) changed on another device") {
                Text(conflict.theirs)
                    .textSelection(.enabled)
                HStack {
                    Button("Use this") { edit.resolve(conflict.field, with: task, keepMine: false) }
                    Spacer()
                    Button("Keep mine") { edit.resolve(conflict.field, with: task, keepMine: true) }
                }
                .buttonStyle(.borderless)
            }
        }
    }

    /// Text typed in a task that can no longer take it.
    private func unsavedSection(why: String) -> some View {
        Section("Your unsaved text") {
            Label(why, systemImage: "lock.fill")
                .font(.callout)
                .foregroundStyle(.orange)
            Text(edit.unsavedText)
                .textSelection(.enabled)
            HStack {
                CopyButton(text: edit.unsavedText, title: "Copy", name: "unsaved text")
                Spacer()
                Button("Discard", role: .destructive) {
                    if let task { edit = TaskEdit(task) } else { edit = TaskEdit() }
                }
            }
            .buttonStyle(.borderless)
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
        let approves = trigger == TaskDisplay.approveTrigger
        // At once, so the status and the actions are seen changing (or the refusal, also on top).
        if approves { scrollsToTop += 1 }
        Task {
            await runAction {
                // A hold landing after the action would hold the task in its new status.
                _ = await holdCall?.result
                if approves {
                    try await store.approveFromDetails(task, holder: holder)
                } else {
                    try await store.fire(trigger, on: task, holder: holder)
                }
                // The transition ended this editor's hold; unsaved text needs a new one.
                endHold(release: false)
                if !edit.hasChanges { focusedField = nil }
                updateHold()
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
                            endHold(release: false)
                            edit = TaskEdit()
                            store.keptEdits[asked.id] = nil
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

    // MARK: Notifications and checks

    /// A failed fetch keeps what is on screen; the next event or reconnect tries again.
    private func loadNotifications() async {
        guard let loaded = try? await store.taskNotifications(taskID), !Task.isCancelled else { return }
        notifications = loaded
    }

    /// Like loadNotifications. The runner posts the checks just before the task turns done, whose
    /// task.updated fetches them.
    private func loadChecks() async {
        guard let loaded = try? await store.taskChecks(taskID), !Task.isCancelled else { return }
        checks = loaded
    }

    private func openLink(_ url: URL) {
        #if os(iOS)
        // A new Claudio needs the app to quit: InboxView does that for a tapped notification.
        if AppQuickAction.installsThisApp(url, infoDictionary: Bundle.main.infoDictionary) {
            PushManager.shared.pendingLink = url
            // The countdown is behind a sheet, and waits for it to close.
            closeToInstall = screenPresentation == .sheet
            return
        }
        #endif
        openURL(url) { accepted in
            if !accepted { errorMessage = "Couldn't open \(url.absoluteString)" }
        }
    }

    // MARK: Editing

    /// Shows the task's text: on opening, what was typed and not saved before, if anything.
    private func syncFields() {
        guard let task else { return }
        if loadedTaskID != task.id || loadedServer != store.serverURL {
            if loadedTaskID != nil { endHold() }
            errorMessage = nil
            lockedMessage = nil
            loadedTaskID = task.id
            loadedServer = store.serverURL
            if var kept = store.keptEdits[task.id] {
                kept.follow(task)
                // Saved from elsewhere meanwhile: nothing left to offer.
                if !kept.hasChanges { store.keptEdits[task.id] = nil }
                edit = kept
            } else {
                edit = TaskEdit(task)
            }
        }
        edit.follow(task)
    }

    /// Loads a task no list has. Kept text is shown also when the task cannot be had.
    private func loadMissingTask() async {
        // The flags stay until there is an answer: clearing them first would swap the screen for
        // the spinner and back on every reload.
        guard listedTask == nil else { return }
        do {
            isGone = try await !store.loadTask(taskID)
            lookupRefused = false
            lookupFailed = false
        } catch {
            guard !Task.isCancelled, !(error is CancellationError) else { return }
            lookupRefused = error is APIError
            lookupFailed = true
        }
        if isGone || lookupFailed, loadedTaskID != taskID || loadedServer != store.serverURL, task == nil {
            endHold()
            loadedTaskID = taskID
            loadedServer = store.serverURL
            edit = store.keptEdits[taskID] ?? TaskEdit()
        }
    }

    /// What was learnt about a missing task, for another task or server.
    private func forgetLookup() {
        isGone = false
        lookupRefused = false
        lookupFailed = false
    }

    /// Sets `busy` and `saving` before the task runs so a second tap or shortcut cannot save twice.
    private func startSaving(for task: ClaudioTask) {
        guard !busy else { return }
        busy = true
        saving = true
        Task { await saveEdits(for: task) }
    }

    private func saveEdits(for task: ClaudioTask) async {
        // The newest copy: it may have changed since the button was drawn.
        let newest = self.task ?? task
        let sent = edit.request(over: newest)
        let server = store.serverURL
        saving = true
        defer { saving = false }
        await runAction {
            let saved = try await store.updateTask(newest.id, app: newest.app, sent)
            guard server == store.serverURL else { return }
            edit.saved(sent, as: saved)
            if !edit.hasChanges { focusedField = nil }
            updateHold()
        }
    }

    /// Cancel: drops the local edits and lets the task go, unless the open screen holds it.
    private func cancelEdits(for task: ClaudioTask) {
        focusedField = nil
        edit = TaskEdit(task)
        if !TaskHold.appliesWhileOpen(task) { endHold() }
    }

    /// Moves the task to another app. Unsaved text is not sent and stays in the fields.
    private func moveTask(_ task: ClaudioTask, to app: String) {
        guard !busy, app != task.app else { return }
        Task {
            moving = true
            defer { moving = false }
            await runAction { try await store.moveTask(task, to: app) }
        }
    }

    // MARK: Hold

    /// Something the user did in the editor.
    private func userWasHere() {
        lastInput = .now
        updateHold()
    }

    private var needsHold: Bool {
        TaskHold.isNeeded(
            whileOpen: TaskHold.appliesWhileOpen(task),
            inForeground: !inBackground,
            focused: focusedField != nil,
            dictating: dictatingTitle || dictatingPrompt,
            unsaved: edit.hasChanges,
            idle: Date.now.timeIntervalSince(lastInput)
        )
    }

    /// Holds the task on the server while it is being edited, or open and not placed yet, so the
    /// orchestrator and runner leave it alone, and lets it go when it is not. Hold failures never
    /// block editing; they are only logged.
    private func updateHold() {
        guard isShown, needsHold, let task, task.holdable else {
            endHold()
            return
        }
        guard heartbeat == nil else { return }
        let id = task.id
        let previous = releasing
        holdServer = store.serverURL
        heartbeat = Task {
            await previous?.value
            while !Task.isCancelled, needsHold {
                guard await hold(id) else { return }
                try? await Task.sleep(for: .seconds(TaskHold.heartbeatInterval))
            }
            if !Task.isCancelled { endHold() }
        }
    }

    /// One hold call. Returns false when the task already started (409); the task the server
    /// sent back then turns the fields read-only.
    private func hold(_ id: Int64) async -> Bool {
        let app = graphApp ?? ""
        let call = Task { try await store.fireHold("hold", id, app: app, holder: holder) }
        holdCall = call
        defer { holdCall = nil }
        do {
            try await call.value
            lockedMessage = nil
            return true
        } catch let error as APIError where error.statusCode == 409 {
            guard !Task.isCancelled else { return false }
            holdLog.info("task \(id) refused hold; editing locked")
            lockedMessage = error.message
            endHold(release: false)
            return false
        } catch {
            if !(error is CancellationError) {
                holdLog.error("hold task \(id) failed: \(error.localizedDescription)")
            }
            return true
        }
    }

    /// Stops the heartbeat and, when `release`, lets the task go back to its previous status.
    /// A failed release is only logged; the lease lapses by itself.
    private func endHold(release: Bool = true) {
        guard let beat = heartbeat else { return }
        beat.cancel()
        heartbeat = nil
        guard release, holdServer == store.serverURL, let id = loadedTaskID else { return }
        let app = graphApp ?? ""
        releasing = Task {
            await beat.value
            do {
                try await store.fireHold("release", id, app: app, holder: holder)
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

/// When to load the task by itself: it is in no list, its copy is gone, or on reconnecting.
private struct MissingTaskKey: Equatable {
    var id: Int64
    var missing: Bool
    var loaded: Bool
    var connected: Bool
    var server: URL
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
        #if os(macOS)
        .frame(minWidth: 460, idealWidth: 560, minHeight: 320, idealHeight: 620)
        #endif
    }
}
