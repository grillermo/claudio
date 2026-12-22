import SwiftUI
import ClaudioCore

struct InboxView: View {
    @Environment(InboxStore.self) private var store
    @Environment(\.scenePhase) private var scenePhase
    @Environment(\.openURL) private var openURL
    @State private var selectedTab: AppTab = .inbox
    @State private var inboxSegment: InboxSegment = .next
    @State private var openPath: [InboxRoute] = []
    /// The Completed tab's stack: a task id opens that task's details.
    @State private var completedPath: [CompletedRoute] = []
    /// The Apps tab's stack: an app name opens that app's graph.
    @State private var appsPath: [String] = []
    @State private var updateChecker = UpdateChecker()

    var body: some View {
        VStack(spacing: 0) {
            if let version = updateChecker.availableVersion, let url = updateChecker.installURL {
                UpdateBannerView(
                    version: version,
                    onInstall: { openURL(url) },
                    onDismiss: { updateChecker.dismiss() }
                )
            }
            TabView(selection: $selectedTab) {
                Tab("Inbox", systemImage: "tray", value: AppTab.inbox) {
                    NavigationStack(path: $openPath) {
                        InboxSegmentsView(segment: $inboxSegment)
                            .newTaskButton(onCreated: showCreatedTask)
                            .navigationTitle("Inbox")
                            .toolbar { ConnectionBadge(connected: store.connected) }
                    }
                }
                .badge(store.open.count)
                Tab("Completed", systemImage: "checkmark.circle", value: AppTab.completed) {
                    NavigationStack(path: $completedPath) {
                        CompletedTasksView(onCreated: showCreatedTask)
                            .navigationTitle("Completed")
                            .toolbar { ConnectionBadge(connected: store.connected) }
                    }
                }
                Tab("Apps", systemImage: "point.3.connected.trianglepath.dotted", value: AppTab.apps) {
                    NavigationStack(path: $appsPath) {
                        AppsView()
                    }
                }
                Tab("Settings", systemImage: "gear", value: AppTab.settings) {
                    NavigationStack { SettingsView() }
                }
            }
        }
        .task {
            await updateChecker.checkIfNeeded()
        }
        .onChange(of: scenePhase) {
            if scenePhase == .active {
                Task { await updateChecker.checkIfNeeded() }
                Task {
                    try? await store.refresh()
                    #if canImport(UIKit)
                    await PushManager.shared.refreshAuthorizationStatus()
                    #endif
                }
            }
        }
        #if canImport(UIKit)
        .task(id: PushManager.shared.pendingRoute) {
            await openPendingPush()
        }
        #endif
    }

    /// A task was just created from the New Task sheet: open its app's graph in the Apps tab,
    /// where GraphView refreshes the graph, then centers and highlights the new node.
    private func showCreatedTask(_ task: ClaudioTask) {
        let target = GraphFocusTarget(createdTask: task)
        store.graphFocus = target
        selectedTab = .apps
        appsPath = [target.app]
    }

    #if canImport(UIKit)
    private func openPendingPush() async {
        guard let route = PushManager.shared.pendingRoute else { return }
        let tab = AppTab.tab(for: route)
        switch route {
        case .question(let id):
            if !store.open.contains(where: { $0.id == id }) {
                try? await store.refresh()
            }
            guard !Task.isCancelled else { return }
            selectedTab = tab
            if let question = store.open.first(where: { $0.id == id })
                ?? store.answered.first(where: { $0.id == id }) {
                inboxSegment = InboxSegment.segment(for: question)
                // A question with a task opens through that task's screen, so Back lands there.
                openPath = InboxRoute.path(to: question)
            }
        case .taskDetail(let id):
            if !store.tasks.contains(where: { $0.id == id }) {
                try? await store.refresh()
            }
            guard !Task.isCancelled else { return }
            selectedTab = tab
            completedPath = [.taskDetail(id)]
        }
        if PushManager.shared.pendingRoute == route {
            PushManager.shared.pendingRoute = nil
        }
    }
    #endif
}

/// The Inbox tab's root: a Next / Answered segmented control over the matching list.
/// Both segments push InboxRoute values, so one destination here serves either of them.
struct InboxSegmentsView: View {
    @Binding var segment: InboxSegment
    @Environment(InboxStore.self) private var store

    var body: some View {
        VStack(spacing: 0) {
            Picker("Show", selection: $segment) {
                ForEach(InboxSegment.allCases) { Text($0.title).tag($0) }
            }
            .pickerStyle(.segmented)
            .padding(.horizontal)
            .padding(.vertical, 8)
            switch segment {
            case .next:
                OpenInboxList(sections: store.inboxSections)
            case .answered:
                QuestionList(questions: store.answered, empty: "Nothing answered yet")
            }
        }
        .navigationDestination(for: InboxRoute.self) { route in
            switch route {
            case .task(let id): TaskQuestionsView(taskId: id)
            case .question(let q): QuestionDetailView(question: q)
            case .taskDetail(let id): TaskDetailView(taskId: id)
            }
        }
    }
}

struct QuestionList: View {
    var questions: [Question]
    var empty: String

    var body: some View {
        List(questions) { q in
            NavigationLink(value: InboxRoute.question(q)) { QuestionRow(question: q) }
        }
        .overlay { if questions.isEmpty { ContentUnavailableView(empty, systemImage: "tray") } }
    }
}

/// The Next segment: tasks with open questions, open questions with no task, then draft tasks.
struct OpenInboxList: View {
    var sections: InboxSections

    var body: some View {
        List {
            if !sections.taskGroups.isEmpty {
                Section("Tasks") {
                    ForEach(sections.taskGroups) { group in
                        NavigationLink(value: InboxRoute.task(group.taskId)) { TaskGroupRow(group: group) }
                    }
                }
            }
            if !sections.taskless.isEmpty {
                Section {
                    ForEach(sections.taskless) { q in
                        NavigationLink(value: InboxRoute.question(q)) { QuestionRow(question: q) }
                    }
                } header: {
                    if !sections.taskGroups.isEmpty { Text("Other questions") }
                }
            }
            if !sections.drafts.isEmpty {
                Section("Drafts") {
                    ForEach(sections.drafts) { task in
                        NavigationLink(value: InboxRoute.taskDetail(task.id)) { DraftTaskRow(task: task) }
                    }
                }
            }
        }
        .overlay {
            if sections.isEmpty {
                ContentUnavailableView("Nothing next", systemImage: "tray")
            }
        }
    }
}

/// The Completed tab's root: every done task, newest first, loaded a page at a time as the
/// last row scrolls into view.
struct CompletedTasksView: View {
    var onCreated: (ClaudioTask) -> Void = { _ in }
    @Environment(InboxStore.self) private var store

    var body: some View {
        let feed = store.completed
        List {
            ForEach(feed.tasks) { task in
                NavigationLink(value: CompletedRoute.taskDetail(task.id)) {
                    CompletedTaskRow(task: task)
                }
                .onAppear { store.completedRowAppeared(task.id) }
            }
            if let error = feed.error {
                CompletedRetryRow(message: error) {
                    Task { await store.retryCompleted() }
                }
            } else if feed.isLoading {
                HStack {
                    Spacer()
                    ProgressView()
                    Spacer()
                }
                .listRowSeparator(.hidden)
            }
        }
        .overlay {
            if feed.tasks.isEmpty, feed.loaded, feed.error == nil, !feed.isLoading {
                ContentUnavailableView("No completed tasks", systemImage: "checkmark.circle")
            }
        }
        .task { await store.loadCompletedIfNeeded() }
        .refreshable {
            await store.reloadCompleted()
            try? await store.refresh()
        }
        .navigationDestination(for: CompletedRoute.self) { route in
            switch route {
            case .taskDetail(let id): TaskDetailView(taskId: id, onCreated: onCreated)
            }
        }
    }
}

/// The Completed list's last row after a failed load: the error and a Retry button.
struct CompletedRetryRow: View {
    var message: String
    var retry: () -> Void

    var body: some View {
        HStack {
            Label(message, systemImage: "exclamationmark.triangle")
                .font(.footnote)
                .foregroundStyle(.secondary)
                .lineLimit(2)
            Spacer()
            Button("Retry", action: retry)
                .buttonStyle(.bordered)
        }
    }
}

struct CompletedTaskRow: View {
    var task: ClaudioTask

    private var displayTitle: String {
        let trimmed = task.title.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? "Task #\(task.id)" : trimmed
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(displayTitle)
                .font(.headline)
                .lineLimit(2)
            HStack(spacing: 6) {
                Text(task.app)
                    .font(.caption)
                    .foregroundStyle(.secondary)
                Spacer()
                if let completedAt = task.completedAt {
                    Text(completedAt, format: .relative(presentation: .named))
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
            }
        }
        .padding(.vertical, 2)
    }
}

/// Read-only details view for a task opened from the Completed tab or a task push notification.
struct TaskDetailView: View {
    var taskId: Int64
    var onCreated: (ClaudioTask) -> Void = { _ in }
    @Environment(InboxStore.self) private var store
    @State private var showingFollowUp = false
    /// The follow-up task the sheet created, handed to onCreated after dismissal so navigation
    /// does not fight the sheet closing.
    @State private var createdFollowUp: ClaudioTask?

    private var task: ClaudioTask? {
        store.tasks.first { $0.id == taskId } ?? store.completed.tasks.first { $0.id == taskId }
    }

    var body: some View {
        Group {
            if let task {
                Form {
                    Section("Status") {
                        LabeledContent("State") {
                            StatusPill(
                                text: taskStatusLabel(task.displayStatus),
                                color: taskStatusColor(task.displayStatus)
                            )
                        }
                        LabeledContent("App", value: task.app)
                        LabeledContent("Kind", value: task.taskKind.rawValue)
                        if let completedAt = task.completedAt {
                            LabeledContent("Completed") {
                                Text(completedAt, format: .relative(presentation: .named))
                            }
                        }
                        if let branch = task.branch, !branch.isEmpty {
                            LabeledContent("Branch", value: branch)
                        }
                    }

                    if let summary = task.summary, !summary.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                        Section("Summary") {
                            Text(summary)
                                .textSelection(.enabled)
                        }
                    }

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

                    if VVTermLink.url(for: task) != nil {
                        Section {
                            OpenInVVTermButton(task: task)
                        }
                    }

                    if task.status == "done" {
                        Section {
                            Button {
                                showingFollowUp = true
                            } label: {
                                Label("Add follow-up task", systemImage: "mic.fill")
                                    .font(.headline)
                                    .frame(maxWidth: .infinity, minHeight: 36)
                            }
                            .buttonStyle(.borderedProminent)
                            .listRowInsets(EdgeInsets())
                            .listRowBackground(Color.clear)
                        }
                    }
                }
            } else {
                ContentUnavailableView("Task not found", systemImage: "exclamationmark.triangle")
            }
        }
        .sheet(isPresented: $showingFollowUp, onDismiss: {
            guard let created = createdFollowUp else { return }
            createdFollowUp = nil
            onCreated(created)
        }) {
            if let task {
                VoiceTaskSheet(followUpTo: task) { created in
                    createdFollowUp = created
                }
            }
        }
        .navigationTitle(task.flatMap {
            let t = $0.title.trimmingCharacters(in: .whitespacesAndNewlines)
            return t.isEmpty ? nil : t
        } ?? "Task #\(taskId)")
        #if os(iOS)
        .navigationBarTitleDisplayMode(.inline)
        #endif
    }
}

struct TaskGroupRow: View {
    var group: InboxTaskGroup

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(group.title).font(.headline).lineLimit(2)
            HStack(spacing: 6) {
                Text(group.app).font(.caption).foregroundStyle(.secondary)
                if let task = group.task {
                    StatusPill(text: taskStatusLabel(task.displayStatus), color: taskStatusColor(task.displayStatus))
                }
                Spacer()
                Text(group.questions.count == 1 ? "1 question" : "\(group.questions.count) questions")
                    .font(.caption).foregroundStyle(.orange)
            }
            if let task = group.task {
                TaskSessionLabel(task: task)
            }
        }
        .padding(.vertical, 2)
        .contextMenu {
            if let task = group.task {
                CopySessionMenuItem(task: task)
            }
        }
    }
}

/// A draft task in the Next segment: its title, app and status.
struct DraftTaskRow: View {
    var task: ClaudioTask

    private var displayTitle: String {
        let trimmed = task.title.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? "Task #\(task.id)" : trimmed
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(displayTitle).font(.headline).lineLimit(2)
            HStack(spacing: 6) {
                Text(task.app).font(.caption).foregroundStyle(.secondary)
                StatusPill(text: taskStatusLabel(task.displayStatus), color: taskStatusColor(task.displayStatus))
                Spacer()
            }
        }
        .padding(.vertical, 2)
    }
}

/// One task's open questions. Reads the store so answering one drops it from the list.
struct TaskQuestionsView: View {
    var taskId: Int64
    @Environment(InboxStore.self) private var store

    private var group: InboxTaskGroup? {
        store.inboxSections.taskGroups.first { $0.taskId == taskId }
    }

    var body: some View {
        let questions = group?.questions ?? []
        List {
            if let group {
                Section {
                    VStack(alignment: .leading, spacing: 4) {
                        Text(group.title).font(.title3.bold())
                        HStack(spacing: 6) {
                            Text(group.app).font(.subheadline).foregroundStyle(.secondary)
                            if let task = group.task {
                                StatusPill(text: taskStatusLabel(task.displayStatus), color: taskStatusColor(task.displayStatus))
                            }
                        }
                        if let task = group.task, let session = task.resumeSessionLabel {
                            HStack(spacing: 6) {
                                TaskSessionLabel(task: task, selectable: true)
                                Button {
                                    copySessionName(session)
                                } label: {
                                    Image(systemName: "doc.on.doc")
                                }
                                .buttonStyle(.borderless)
                                .font(.caption)
                                .accessibilityLabel("Copy session name")
                            }
                        }
                    }
                    if let task = group.task {
                        OpenInVVTermButton(task: task)
                    }
                }
            }
            Section("Open questions") {
                ForEach(questions) { q in
                    NavigationLink(value: InboxRoute.question(q)) { QuestionRow(question: q) }
                }
            }
        }
        .overlay { if questions.isEmpty { ContentUnavailableView("No open questions", systemImage: "checkmark.circle") } }
        .navigationTitle(group?.title ?? "Task #\(taskId)")
        #if os(iOS)
        .navigationBarTitleDisplayMode(.inline)
        #endif
    }
}

struct QuestionRow: View {
    var question: Question

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack {
                Text(question.header).font(.caption.bold())
                Text(question.label).font(.caption).foregroundStyle(.secondary)
                if question.stale {
                    Text("session gone").font(.caption2).padding(.horizontal, 4)
                        .background(.orange.opacity(0.2), in: .capsule)
                }
            }
            Text(question.question).lineLimit(2)
            if let a = question.answer {
                Text(AnswerSummary.text(a)).font(.caption).foregroundStyle(.secondary).lineLimit(1)
            }
        }
    }
}

struct ConnectionBadge: View {
    var connected: Bool
    var body: some View {
        Image(systemName: connected ? "wifi" : "wifi.slash")
            .foregroundStyle(connected ? .green : .red)
            .accessibilityLabel(connected ? "Connected" : "Disconnected")
    }
}
