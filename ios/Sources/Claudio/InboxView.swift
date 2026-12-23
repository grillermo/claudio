import SwiftUI
import ClaudioCore

struct InboxView: View {
    @Environment(InboxStore.self) private var store
    @Environment(\.scenePhase) private var scenePhase
    @Environment(\.openURL) private var openURL
    @State private var selectedTab: AppTab = .inbox
    @State private var openPath: [InboxRoute] = []
    /// The Completed tab's stack: a done task's details, an answered question or a decided review.
    @State private var completedPath: [CompletedRoute] = []
    /// The Apps tab's stack: an app name opens that app's graph.
    @State private var appsPath: [String] = []
    @State private var updateChecker = UpdateChecker()
    @State private var updateInstaller = UpdateInstaller()
    /// The three-dot menu's Settings item opens SettingsView in a sheet.
    @State private var showingSettings = false
    /// The tab bar's New Task item opens the voice New Task sheet.
    @State private var showingNewTask = false

    var body: some View {
        VStack(spacing: 0) {
            if let version = updateChecker.availableVersion, let url = updateChecker.installURL {
                UpdateBannerView(
                    version: version,
                    onInstall: { updateInstaller.install(url, using: openURL) },
                    onDismiss: { updateChecker.dismiss() }
                )
            }
            if let notice = store.notice {
                NoticeBannerView(message: notice) {
                    if store.notice == notice { store.notice = nil }
                }
            }
            TabView(selection: tabSelection) {
                // An action item, not a tab: tabSelection opens the sheet and keeps the
                // previous tab selected, so this content is never shown.
                Tab("New Task", systemImage: "plus.circle.fill", value: AppTab.newTask) {
                    Color.clear
                }
                Tab("Inbox", systemImage: "tray", value: AppTab.inbox) {
                    NavigationStack(path: $openPath) {
                        InboxRootView(
                            onCreated: showCreatedTask,
                            onShowInGraph: showInGraph,
                            onReviewClosed: { openPath = InboxRoute.path(openPath, closingReview: $0) }
                        )
                            // No title: the tab bar already names this tab.
                            .navigationBarTitleDisplayMode(.inline)
                            .toolbar { statusToolbar }
                    }
                }
                // The number of rows in the Inbox's Next list (the app icon badge still
                // counts open questions and reviews: see InboxStore.badgeCount). Drawn in
                // blue by UITabBarItem.appearance().badgeColor in ClaudioAppDelegate; hidden at 0.
                .badge(store.inboxSections.itemCount)
                Tab("Apps", systemImage: "point.3.connected.trianglepath.dotted", value: AppTab.apps) {
                    NavigationStack(path: $appsPath) {
                        AppsView(onCreated: showCreatedTask)
                    }
                }
                Tab("Completed", systemImage: "checkmark.circle", value: AppTab.completed) {
                    NavigationStack(path: $completedPath) {
                        CompletedTasksView(
                            onCreated: showCreatedTask,
                            onShowInGraph: showInGraph,
                            onReviewClosed: { completedPath = CompletedRoute.path(completedPath, closingReview: $0) }
                        )
                            // No title: the tab bar already names this tab.
                            .navigationBarTitleDisplayMode(.inline)
                            .toolbar { statusToolbar }
                    }
                }
            }
        }
        .newTaskSheet(isPresented: $showingNewTask, onCreated: showCreatedTask)
        .sheet(isPresented: $showingSettings) {
            NavigationStack {
                SettingsView()
                    .toolbar {
                        ToolbarItem(placement: .confirmationAction) {
                            Button("Done") { showingSettings = false }
                        }
                    }
            }
            .environment(store)
        }
        .task {
            await updateChecker.checkIfNeeded()
        }
        .onChange(of: selectedTab) { old, new in
            DevLog.event("tab.changed", [
                "from": DevLog.describe(old), "to": DevLog.describe(new),
                "appsPath": DevLog.describe(appsPath), "focus": DevLog.describe(store.graphFocus),
            ])
        }
        .onChange(of: appsPath) { old, new in
            DevLog.event("appsPath.changed", [
                "from": DevLog.describe(old), "to": DevLog.describe(new),
                "tab": DevLog.describe(selectedTab), "focus": DevLog.describe(store.graphFocus),
            ])
        }
        .onChange(of: scenePhase) {
            updateInstaller.scenePhaseChanged(scenePhase)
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

    /// The TabView's selection: a tap on an action item (New Task) opens its sheet instead of
    /// changing the selected tab.
    private var tabSelection: Binding<AppTab> {
        Binding(
            get: { selectedTab },
            set: { tapped in
                let result = AppTab.selecting(tapped, from: selectedTab)
                if result.selection != selectedTab { selectedTab = result.selection }
                if result.presentsNewTask { showingNewTask = true }
            }
        )
    }

    /// The plug connection icon and, beside it, the three-dot menu (Settings, room for more).
    @ViewBuilder
    private var statusToolbar: some View {
        ConnectionBadge(connected: store.connected)
        MoreMenu(onSettings: { showingSettings = true })
    }

    /// A task was just created from the New Task sheet: open its app's graph in the Apps tab,
    /// where GraphView refreshes the graph, then centers and highlights the new node.
    private func showCreatedTask(_ task: ClaudioTask) {
        DevLog.event("showInGraph.created", ["task": String(task.id), "app": task.app])
        showInGraph(GraphFocusTarget(createdTask: task))
    }

    /// Opens the target's app graph in the Apps tab; GraphView centers and highlights the node.
    /// Used after creating a task and by a task's "Show in app graph" link.
    private func showInGraph(_ target: GraphFocusTarget) {
        DevLog.event("showInGraph.start", [
            "target": DevLog.describe(target), "tab": DevLog.describe(selectedTab),
            "appsPath": DevLog.describe(appsPath), "focus": DevLog.describe(store.graphFocus),
            "apps": String(store.apps.count), "appListed": String(store.apps.contains { $0.app == target.app }),
            "graph": DevLog.graphState(store, app: target.app), "activeApp": store.activeApp ?? "nil",
        ])
        store.graphFocus = target
        selectedTab = .apps
        appsPath = [target.app]
        DevLog.event("showInGraph.end", [
            "target": DevLog.describe(target), "tab": DevLog.describe(selectedTab),
            "appsPath": DevLog.describe(appsPath), "focus": DevLog.describe(store.graphFocus),
        ])
    }

    #if canImport(UIKit)
    private func openPendingPush() async {
        guard let route = PushManager.shared.pendingRoute else { return }
        var question: Question?
        var review: Review?
        switch route {
        case .question(let id):
            if !store.open.contains(where: { $0.id == id }) && !store.answered.contains(where: { $0.id == id }) {
                try? await store.refresh()
            }
            question = store.open.first(where: { $0.id == id }) ?? store.answered.first(where: { $0.id == id })
        case .review(let id):
            if store.review(id: id) == nil {
                try? await store.refresh()
            }
            review = store.review(id: id)
        case .taskDetail(let id):
            if !store.tasks.contains(where: { $0.id == id }) {
                try? await store.refresh()
            }
        }
        guard !Task.isCancelled else { return }
        // Open questions and reviews open in the Inbox; answered questions, decided reviews
        // and tasks in Completed.
        let destination = PushDestination.resolve(route, question: question, review: review)
        selectedTab = destination.tab
        switch destination {
        case .inbox(let path):
            // An unknown question leaves the Inbox where it was.
            if !path.isEmpty { openPath = path }
        case .completed(let path):
            completedPath = path
        }
        if PushManager.shared.pendingRoute == route {
            PushManager.shared.pendingRoute = nil
        }
    }
    #endif
}

/// The Inbox tab's root: the Next list (what needs you next) and the screens it pushes.
/// Answered questions and decided reviews live in the Completed tab (CompletedTasksView).
struct InboxRootView: View {
    var onCreated: (ClaudioTask) -> Void = { _ in }
    var onShowInGraph: (GraphFocusTarget) -> Void = { _ in }
    /// A review screen reported a decision: pop review `id` off the Inbox path.
    var onReviewClosed: (Int64) -> Void = { _ in }
    @Environment(InboxStore.self) private var store

    var body: some View {
        OpenInboxList(sections: store.inboxSections)
            .navigationDestination(for: InboxRoute.self) { route in
                switch route {
                // A task with open questions, a running task, and a draft open the same task details screen.
                case .task(let id), .taskDetail(let id):
                    TaskDetailsView(
                        taskID: id,
                        context: .list,
                        onShowInGraph: onShowInGraph,
                        onFollowUpCreated: onCreated
                    )
                case .question(let q): QuestionDetailView(question: q)
                case .review(let id):
                    #if canImport(UIKit)
                    ReviewScreen(reviewID: id) { onReviewClosed(id) }
                    #endif
                }
            }
    }
}

/// The Inbox's Next list: tasks that need review, documents to review, tasks with open questions,
/// open questions with no task, running tasks, then draft tasks.
struct OpenInboxList: View {
    var sections: InboxSections
    @Environment(InboxStore.self) private var store

    var body: some View {
        List {
            if !sections.needsReview.isEmpty {
                Section("Needs review") {
                    ForEach(sections.needsReview) { task in
                        NavigationLink(value: InboxRoute.taskDetail(task.id)) {
                            RunningTaskRow(task: task, projectTitle: store.projectTitle(for: task))
                        }
                    }
                }
            }
            if !store.pendingReviews.isEmpty {
                Section("Reviews") {
                    ForEach(store.pendingReviews) { review in
                        NavigationLink(value: InboxRoute.review(review.id)) { ReviewRow(review: review) }
                    }
                }
            }
            if !sections.taskGroups.isEmpty {
                Section("Tasks") {
                    ForEach(sections.taskGroups) { group in
                        NavigationLink(value: InboxRoute.task(group.taskId)) { TaskGroupRow(group: group, projectTitle: group.task.flatMap(store.projectTitle(for:))) }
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
            if !sections.running.isEmpty {
                Section("Running") {
                    ForEach(sections.running) { task in
                        NavigationLink(value: InboxRoute.taskDetail(task.id)) {
                            RunningTaskRow(task: task, projectTitle: store.projectTitle(for: task))
                        }
                    }
                }
            }
            if !sections.drafts.isEmpty {
                Section("Drafts") {
                    ForEach(sections.drafts) { task in
                        NavigationLink(value: InboxRoute.taskDetail(task.id)) { DraftTaskRow(task: task, projectTitle: store.projectTitle(for: task)) }
                    }
                }
            }
        }
        .overlay {
            if sections.isEmpty && store.pendingReviews.isEmpty {
                ContentUnavailableView("Nothing next", systemImage: "tray")
            }
        }
    }
}

/// The Completed tab's root: answered questions and reviewed (decided or superseded)
/// documents in their own sections at the top, each hidden when empty and collapsible, then
/// every done task, newest first, loaded a page at a time as the last row scrolls into view.
///
/// Search: the field sits in the navigation bar drawer with `.automatic` display mode, so it
/// is tucked under the large title and a short pull-down reveals it; pulling further, past the
/// refresh threshold, is the List's own pull to refresh. Both are UIKit's scroll view gestures,
/// so they never fight. A non-blank query swaps in the server-ranked results
/// (store.completedSearch) and hides the questions and documents sections; clearing it brings
/// back the normal list scrolled where it was.
struct CompletedTasksView: View {
    var onCreated: (ClaudioTask) -> Void = { _ in }
    var onShowInGraph: (GraphFocusTarget) -> Void = { _ in }
    /// A review screen reported a decision: pop review `id` off the Completed path.
    var onReviewClosed: (Int64) -> Void = { _ in }
    @Environment(InboxStore.self) private var store
    @AppStorage("completed.answeredQuestionsExpanded") private var questionsExpanded = true
    @AppStorage("completed.reviewedDocumentsExpanded") private var reviewsExpanded = true
    @State private var searchText = ""
    /// Normal-list rows on screen, and the top one when a search started (to scroll back to).
    @State private var visibleFeedIDs: Set<Int64> = []
    @State private var feedAnchorID: Int64?

    var body: some View {
        let searching = store.completedSearch.isActive
        ScrollViewReader { proxy in
            List {
                if searching {
                    searchRows(store.completedSearch.results)
                } else {
                    answeredSections
                    Section {
                        feedRows(store.completed)
                    } header: {
                        if hasAnsweredSections { Text("Completed tasks") }
                    }
                }
            }
            .overlay { emptyState(searching: searching) }
            .onChange(of: searching) { wasSearching, isSearching in
                if isSearching {
                    feedAnchorID = CompletedSearch.topVisible(in: store.completed.tasks, visible: visibleFeedIDs)
                } else if wasSearching, let id = feedAnchorID {
                    feedAnchorID = nil
                    Task { @MainActor in proxy.scrollTo(id, anchor: .top) }
                }
            }
        }
        .searchable(
            text: $searchText,
            placement: .navigationBarDrawer(displayMode: .automatic),
            prompt: "Search completed tasks"
        )
        .onChange(of: searchText) { store.setCompletedSearchText(searchText) }
        .task { await store.loadCompletedIfNeeded() }
        .refreshable {
            if store.completedSearch.isActive {
                await store.reloadCompletedSearch()
            } else {
                await store.reloadCompleted()
            }
            try? await store.refresh()
        }
        .navigationDestination(for: CompletedRoute.self) { route in
            switch route {
            case .taskDetail(let id):
                TaskDetailsView(
                    taskID: id,
                    context: .list,
                    onShowInGraph: onShowInGraph,
                    onFollowUpCreated: onCreated
                )
            case .question(let q): QuestionDetailView(question: q)
            case .review(let id):
                #if canImport(UIKit)
                ReviewScreen(reviewID: id) { onReviewClosed(id) }
                #endif
            }
        }
    }

    private var hasAnsweredSections: Bool {
        !store.answered.isEmpty || !store.answeredReviews.isEmpty
    }

    /// The answered questions and reviewed documents, each in a section hidden when empty.
    /// Row ids are prefixed so they never clash with the task ids scrollTo uses.
    @ViewBuilder
    private var answeredSections: some View {
        if !store.answered.isEmpty {
            Section {
                if questionsExpanded {
                    ForEach(store.answered) { q in
                        NavigationLink(value: CompletedRoute.question(q)) { QuestionRow(question: q) }
                            .id("question-\(q.id)")
                    }
                }
            } header: {
                CollapsibleHeader(title: "Answered questions", count: store.answered.count, expanded: $questionsExpanded)
            }
        }
        if !store.answeredReviews.isEmpty {
            Section {
                if reviewsExpanded {
                    ForEach(store.answeredReviews) { review in
                        NavigationLink(value: CompletedRoute.review(review.id)) { ReviewRow(review: review) }
                            .id("review-\(review.id)")
                            .swipeActions {
                                Button(role: .destructive) {
                                    Task { try? await store.deleteReview(review) }
                                } label: { Label("Delete", systemImage: "trash") }
                            }
                    }
                }
            } header: {
                CollapsibleHeader(title: "Reviewed documents", count: store.answeredReviews.count, expanded: $reviewsExpanded)
            }
        }
    }

    @ViewBuilder
    private func feedRows(_ feed: CompletedFeed) -> some View {
        ForEach(feed.tasks) { task in
            row(task)
                .onAppear {
                    visibleFeedIDs.insert(task.id)
                    store.completedRowAppeared(task.id)
                }
                .onDisappear { visibleFeedIDs.remove(task.id) }
        }
        footer(feed) { await store.retryCompleted() }
    }

    @ViewBuilder
    private func searchRows(_ results: CompletedFeed) -> some View {
        ForEach(results.tasks) { task in
            row(task)
                .onAppear { store.completedSearchRowAppeared(task.id) }
        }
        footer(results) { await store.retryCompletedSearch() }
    }

    private func row(_ task: ClaudioTask) -> some View {
        NavigationLink(value: CompletedRoute.taskDetail(task.id)) {
            CompletedTaskRow(
                task: task,
                projectTitle: store.projectTitle(for: task),
                seen: store.isSeen(task.id)
            )
        }
    }

    /// The retry row after a failed load, else a spinner while a page loads.
    @ViewBuilder
    private func footer(_ feed: CompletedFeed, retry: @escaping () async -> Void) -> some View {
        if let error = feed.error {
            CompletedRetryRow(message: error) {
                Task { await retry() }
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

    @ViewBuilder
    private func emptyState(searching: Bool) -> some View {
        let feed = searching ? store.completedSearch.results : store.completed
        if feed.tasks.isEmpty, feed.loaded, feed.error == nil, !feed.isLoading, searching || !hasAnsweredSections {
            if searching {
                ContentUnavailableView("No matching tasks", systemImage: "magnifyingglass")
            } else {
                ContentUnavailableView("No completed tasks", systemImage: "checkmark.circle")
            }
        }
    }
}

/// A Completed section header that shows or hides its rows: title, row count and a chevron.
struct CollapsibleHeader: View {
    var title: String
    var count: Int
    @Binding var expanded: Bool

    var body: some View {
        Button {
            withAnimation { expanded.toggle() }
        } label: {
            HStack {
                Text(title)
                Text("\(count)").foregroundStyle(.secondary)
                Spacer()
                Image(systemName: "chevron.right")
                    .rotationEffect(.degrees(expanded ? 90 : 0))
                    .foregroundStyle(.secondary)
            }
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityLabel("\(title), \(count)")
        .accessibilityValue(expanded ? "Expanded" : "Collapsed")
        .accessibilityHint(expanded ? "Hides these rows" : "Shows these rows")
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
    var projectTitle: String?
    /// Already opened on this phone: drawn slightly muted, nothing else changes.
    var seen = false

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(TaskDisplay.title(for: task, projectTitle: projectTitle))
                .font(.headline)
                .lineLimit(2)
            TaskSubtitle(task: task, projectTitle: projectTitle)
            HStack(spacing: 6) {
                Text(task.app)
                    .font(.caption)
                    .foregroundStyle(.secondary)
                ProjectNameLabel(name: projectTitle)
                Spacer()
                if let completedAt = task.completedAt {
                    Text(completedAt, format: .relative(presentation: .named))
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
            }
        }
        .padding(.vertical, 2)
        .opacity(seen ? 0.65 : 1)
    }
}

struct TaskGroupRow: View {
    var group: InboxTaskGroup
    var projectTitle: String?

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(group.task.map { TaskDisplay.title(for: $0, projectTitle: projectTitle) } ?? group.title)
                .font(.headline).lineLimit(2)
            if let task = group.task {
                TaskSubtitle(task: task, projectTitle: projectTitle)
            }
            HStack(spacing: 6) {
                Text(group.app).font(.caption).foregroundStyle(.secondary)
                ProjectNameLabel(name: projectTitle)
                if let task = group.task {
                    StatusPill(text: taskStatusLabel(task.badgeStatus), color: taskStatusColor(task.badgeStatus))
                    NeedsApprovalTag(task: task)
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

/// A running, completing or needs-review task in the Next segment: its title, subtitle, app, status pill,
/// and tmux session name so it can be resumed.
struct RunningTaskRow: View {
    var task: ClaudioTask
    var projectTitle: String?

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(TaskDisplay.title(for: task, projectTitle: projectTitle))
                .font(.headline)
                .lineLimit(2)
            TaskSubtitle(task: task, projectTitle: projectTitle)
            HStack(spacing: 6) {
                Text(task.app)
                    .font(.caption)
                    .foregroundStyle(.secondary)
                ProjectNameLabel(name: projectTitle)
                StatusPill(text: taskStatusLabel(task.badgeStatus), color: taskStatusColor(task.badgeStatus))
                NeedsApprovalTag(task: task)
                Spacer()
            }
            TaskSessionLabel(task: task)
        }
        .padding(.vertical, 2)
        .contextMenu {
            CopySessionMenuItem(task: task)
        }
    }
}

/// A draft task in the Next segment: its title, subtitle, app and status, tagged when it
/// waits for the user's approval.
struct DraftTaskRow: View {
    var task: ClaudioTask
    var projectTitle: String?

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(TaskDisplay.title(for: task, projectTitle: projectTitle)).font(.headline).lineLimit(2)
            TaskSubtitle(task: task, projectTitle: projectTitle)
            HStack(spacing: 6) {
                Text(task.app).font(.caption).foregroundStyle(.secondary)
                ProjectNameLabel(name: projectTitle)
                AwaitingOrchestratorTag(task: task)
                StatusPill(text: TaskStatusText.detailsPill(task.status == TaskHold.onHoldStatus ? TaskHold.onHoldStatus : task.badgeStatus), color: taskStatusColor(task.badgeStatus))
                NeedsApprovalTag(task: task)
                Spacer()
            }
        }
        .padding(.vertical, 2)
    }
}

/// "Needs approval" on a Next row whose task won't run until the user approves it or its
/// project (TaskApproval.isNeeded). Nothing otherwise.
struct NeedsApprovalTag: View {
    var task: ClaudioTask

    var body: some View {
        if TaskApproval.isNeeded(task) {
            Label(TaskApproval.tagText, systemImage: "hand.raised.fill")
                .labelStyle(.titleAndIcon)
                .font(.caption2.weight(.semibold))
                .foregroundStyle(.orange)
                .padding(.horizontal, 6)
                .padding(.vertical, 2)
                .background(.orange.opacity(0.16), in: Capsule())
                .lineLimit(1)
                .fixedSize()
                .accessibilityLabel("Needs your approval")
        }
    }
}

/// The task's project name next to its app on a row: a tag icon and the name, in a small
/// secondary style. Nothing when the task has no project name.
struct ProjectNameLabel: View {
    var name: String?

    var body: some View {
        if let name {
            Label(name, systemImage: "tag")
                .labelStyle(.titleAndIcon)
                .font(.caption2)
                .foregroundStyle(.secondary)
                .lineLimit(1)
                .padding(.horizontal, 6)
                .padding(.vertical, 1)
                .background(.secondary.opacity(0.12), in: .capsule)
                .accessibilityLabel("Project \(name)")
        }
    }
}

/// "Not placed yet" next to the app on a task the orchestrator has not placed in a project
/// (TaskDisplay.isAwaitingOrchestrator), in ProjectNameLabel's style. Nothing otherwise.
struct AwaitingOrchestratorTag: View {
    var task: ClaudioTask

    var body: some View {
        if TaskDisplay.isAwaitingOrchestrator(task) {
            Label(TaskDisplay.awaitingOrchestratorText, systemImage: "hourglass")
                .labelStyle(.titleAndIcon)
                .font(.caption2)
                .foregroundStyle(.secondary)
                .lineLimit(1)
                .fixedSize()
                .padding(.horizontal, 6)
                .padding(.vertical, 1)
                .background(.secondary.opacity(0.12), in: .capsule)
                .accessibilityLabel("Not placed in a project yet")
        }
    }
}

/// A task row's one-line subtitle (TaskDisplay.subtitle); nothing when there is none.
struct TaskSubtitle: View {
    var task: ClaudioTask
    var projectTitle: String?

    var body: some View {
        if let subtitle = TaskDisplay.subtitle(for: task, projectTitle: projectTitle) {
            Text(subtitle).font(.subheadline).foregroundStyle(.secondary).lineLimit(1)
        }
    }
}

/// One review in the Inbox or the Completed tab's Reviewed documents: document icon, title, app, version, annotations.
/// A revising review shows a spinner (an agent is on it); a decided one shows its decision.
struct ReviewRow: View {
    var review: Review

    var body: some View {
        HStack(alignment: .top, spacing: 10) {
            Image(systemName: "doc.text").foregroundStyle(.secondary)
            VStack(alignment: .leading, spacing: 4) {
                Text(review.title).lineLimit(2)
                HStack(spacing: 6) {
                    Text(review.label)
                    Text("v\(review.version)")
                    if review.annotationCount > 0 {
                        Label("\(review.annotationCount)", systemImage: "text.bubble")
                    }
                }
                .font(.caption).foregroundStyle(.secondary)
                if review.status == .revising {
                    HStack(spacing: 6) {
                        ProgressView().controlSize(.mini)
                        Text(review.revisionTaskId.map { "Revising · task #\($0)" } ?? "Revising")
                    }
                    .font(.caption).foregroundStyle(.secondary)
                } else if review.status == .superseded {
                    Text("Superseded").font(.caption).foregroundStyle(.secondary)
                } else if let decision = review.decision {
                    Text(decision.title).font(.caption).foregroundStyle(.secondary)
                }
            }
        }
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

/// The three-dot menu next to the plug icon. Add new items here.
struct MoreMenu: View {
    var onSettings: () -> Void
    var body: some View {
        Menu {
            Button("Settings", systemImage: "gear", action: onSettings)
        } label: {
            Image(systemName: "ellipsis.circle")
                .accessibilityLabel("More")
        }
    }
}

struct ConnectionBadge: View {
    var connected: Bool
    var body: some View {
        Image(systemName: connected ? "powerplug.fill" : "powerplug")
            .foregroundStyle(connected ? .green : .red)
            .accessibilityLabel(connected ? "Connected" : "Disconnected")
    }
}
