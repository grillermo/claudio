import SwiftUI
import ClaudioCore

struct InboxView: View {
    @Environment(InboxStore.self) private var store
    @Environment(\.scenePhase) private var scenePhase
    @Environment(\.openURL) private var openURL
    @State private var selectedTab: AppTab = .cards
    @State private var tasksSubtab: TasksSubtab = .inbox
    /// The Tasks tab's stack, over whichever subtab is picked.
    @State private var tasksPath: [InboxRoute] = []
    /// The Cards tab's stack: tapping a card body or non-sheet CTA pushes here.
    @State private var cardsPath: [InboxRoute] = []
    /// Counts the visits to the Completed subtab. Its view stays alive while another tab is
    /// shown or the app is in the background, so this is what tells it to place its "New"
    /// divider afresh.
    @State private var completedVisit = 0
    /// Set in the background, until the app is active again.
    @State private var wasInBackground = false
    /// The Loops tab's stack: loop details and tasks opened from runs or task pills.
    @State private var loopsPath: [LoopsRoute] = []
    @State private var updateChecker = UpdateChecker()
    #if os(iOS)
    @State private var updateInstaller = UpdateInstaller()
    #endif
    /// The three-dot menu's Settings item opens SettingsView in a sheet.
    @State private var showingSettings = false
    /// The three-dot menu's Statistics item opens StatisticsView in a sheet.
    @State private var showingStatistics = false
    /// The three-dot menu's Change Log item opens ChangeLogView in a sheet.
    @State private var showingChangeLog = false
    /// The three-dot menu's Orchestrator Queue item opens OrchestratorQueueView in a sheet.
    @State private var showingQueue = false
    /// The bell icon opens NotificationsListView in a sheet.
    @State private var showingNotifications = false
    /// The tab bar's New Task item opens the voice New Task sheet.
    @State private var showingNewTask = false
    #if canImport(UIKit)
    /// The pending push and when it was first tried, until it is opened or dropped.
    @State private var pushAttempt: (route: PushRoute, since: ContinuousClock.Instant)?
    #endif

    var body: some View {
        VStack(spacing: 0) {
            updateBanner
            if let notice = store.notice {
                NoticeBannerView(message: notice) {
                    if store.notice == notice { store.notice = nil }
                }
            }
            FailedTaskSendsBannerView()
            TabView(selection: tabSelection) {
                // An action item, not a tab: tabSelection opens the sheet and keeps the
                // previous tab selected, so this content is never shown.
                Tab("New Task", systemImage: "plus.circle.fill", value: AppTab.newTask) {
                    Color.clear
                }
                Tab("Cards", systemImage: "square.grid.2x2", value: AppTab.cards) {
                    NavigationStack(path: $cardsPath) {
                        ProjectCardsView(
                            onNavigate: { cardsPath.append($0) },
                            onShowInGraph: showInGraph,
                            onShowAppGraph: showAppGraph
                        )
                        .navigationDestination(for: InboxRoute.self) { route in
                            switch route {
                            case .task(let id), .taskDetail(let id):
                                TaskDetailsView(
                                    taskID: id,
                                    context: .list,
                                    onShowInGraph: showInGraph,
                                    onFollowUpCreated: showCreatedTask,
                                    onDelete: { deletedID in
                                        cardsPath.removeAll { $0 == .task(deletedID) || $0 == .taskDetail(deletedID) }
                                    }
                                )
                            case .question(let q):
                                QuestionDetailView(question: q)
                            case .questionGroup(let group):
                                QuestionGroupView(route: group)
                            case .review(let id):
                                ReviewScreen(reviewID: id) {
                                    cardsPath = InboxRoute.path(cardsPath, closingReview: id)
                                }
                            case .appGraph(let app):
                                GraphView(app: app, onCreated: showCreatedTask)
                            }
                        }
                    }
                }
                Tab("Tasks", systemImage: "checklist", value: AppTab.tasks) {
                    NavigationStack(path: $tasksPath) {
                        TasksRootView(
                            subtab: $tasksSubtab,
                            completedVisit: completedVisit,
                            isAtRoot: tasksPath.isEmpty,
                            onCreated: showCreatedTask,
                            onShowInGraph: showInGraph,
                            onReviewClosed: { tasksPath = InboxRoute.path(tasksPath, closingReview: $0) }
                        )
                            // No title: the tab bar already names this tab.
                            #if os(iOS)
                            .navigationBarTitleDisplayMode(.inline)
                            #endif
                            .statusToolbar()
                    }
                }
                // How many things need the user's attention, not the Inbox's rows (running
                // tasks are left out: see InboxSections.attentionCount). The app icon badge
                // counts only open questions and reviews (InboxStore.badgeCount). Hidden at 0,
                // "99+" above 99 (InboxTabBadge); drawn in blue by TabBarBadgeTint below.
                .badge(InboxTabBadge.text(count: store.attentionCount).map { Text($0) })
                Tab("Loops", systemImage: "repeat", value: AppTab.loops) {
                    NavigationStack(path: $loopsPath) {
                        LoopsListView()
                            .navigationDestination(for: LoopsRoute.self) { route in
                                switch route {
                                case .loop(let slug):
                                    LoopDetailView(
                                        slug: slug,
                                        onOpenTask: { loopsPath.append(.task($0)) },
                                        // A task pushed on top of the loop stays.
                                        onDeleted: { loopsPath.removeAll { $0 == .loop(slug) } }
                                    )
                                case .task(let id):
                                    TaskDetailsView(
                                        taskID: id,
                                        context: .list,
                                        onShowInGraph: showInGraph,
                                        onFollowUpCreated: showCreatedTask,
                                        onDelete: { deletedID in
                                            loopsPath.removeAll { $0 == .task(deletedID) }
                                        }
                                    )
                                case .appGraph(let app):
                                    GraphView(app: app, onCreated: showCreatedTask)
                                }
                            }
                    }
                }
            }
            .tabStackScreens(
                showSettings: { showingSettings = true },
                showStatistics: { showingStatistics = true },
                showChangeLog: { showingChangeLog = true },
                showNotifications: { showingNotifications = true },
                showQueue: { showingQueue = true }
            )
            #if canImport(UIKit)
            .background(TabBarBadgeTint(count: store.attentionCount))
            #endif
        }
        .newTaskSheet(isPresented: $showingNewTask)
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
        .sheet(isPresented: $showingStatistics) {
            NavigationStack {
                StatisticsView()
                    .toolbar {
                        ToolbarItem(placement: .confirmationAction) {
                            Button("Done") { showingStatistics = false }
                        }
                    }
            }
            .sheetScreens()
            .environment(store)
        }
        .sheet(isPresented: $showingChangeLog) {
            NavigationStack {
                ChangeLogView()
                    .toolbar {
                        ToolbarItem(placement: .confirmationAction) {
                            Button("Done") { showingChangeLog = false }
                        }
                    }
            }
            .sheetScreens()
        }
        .sheet(isPresented: $showingQueue) {
            NavigationStack {
                OrchestratorQueueView()
                    .toolbar {
                        ToolbarItem(placement: .confirmationAction) {
                            Button("Done") { showingQueue = false }
                        }
                    }
            }
            .sheetScreens()
            .environment(store)
        }
        .sheet(isPresented: $showingNotifications) {
            NavigationStack {
                NotificationsListView { notification, tap in
                    showingNotifications = false
                    handleBellSelection(notification, tap: tap)
                }
                .toolbar {
                    ToolbarItem(placement: .confirmationAction) {
                        Button("Done") { showingNotifications = false }
                    }
                }
            }
            .sheetScreens()
            .environment(store)
        }
        .task {
            await updateChecker.checkIfNeeded()
        }
        #if os(iOS)
        .onChange(of: store.publishedIOSVersion, initial: true) {
            if let version = store.publishedIOSVersion { updateChecker.received(version: version) }
        }
        .task(id: AutoPromptKey(version: updateChecker.availableVersion, sceneActive: scenePhase == .active)) {
            await promptForUpdateWhenIdle()
        }
        .onAppear { updateInstaller.beforeExit = { store.flushViewed() } }
        #endif
        .onChange(of: selectedTab) { old, new in
            DevLog.event("tab.changed", [
                "from": DevLog.describe(old), "to": DevLog.describe(new),
                "focus": DevLog.describe(store.graphFocus),
            ])
        }
        .onChange(of: tasksSubtab) { old, new in
            DevLog.event("tasksSubtab.changed", ["from": old.rawValue, "to": new.rawValue])
        }
        .onChange(of: selectedTab == .tasks && tasksSubtab == .completed) { _, shown in
            if shown { completedVisit += 1 }
        }
        .onChange(of: scenePhase) {
            #if os(iOS)
            updateInstaller.scenePhaseChanged(scenePhase)
            #endif
            if scenePhase != .active { store.flushViewed() }
            if scenePhase == .background { wasInBackground = true }
            if scenePhase == .active {
                let returned = wasInBackground
                wasInBackground = false
                if returned {
                    store.becameStale()
                    completedVisit += 1
                }
                Task { await updateChecker.checkIfNeeded() }
                Task {
                    if returned {
                        await store.refreshAfterBackground()
                    } else {
                        try? await store.refresh()
                    }
                    #if canImport(UIKit)
                    await PushManager.shared.refreshAuthorizationStatus()
                    #endif
                }
            }
        }
        #if canImport(UIKit)
        // Again on reconnecting: a push tapped while offline opens once the server answers.
        .task(id: PendingPushKey(route: PushManager.shared.pendingRoute, connected: store.connected)) {
            await openPendingPush()
        }
        // A link waits for the app to be active: a tap can be what launches it.
        .task(id: PendingLinkKey(link: PushManager.shared.pendingLink, active: scenePhase == .active)) {
            openPendingLink()
        }
        // Mark tapped system notifications read once the server is reachable.
        .task(id: PendingReadKey(ids: PushManager.shared.pendingReadNotificationIDs, connected: store.connected)) {
            await drainPendingReadNotifications()
        }
        #endif
    }

    #if os(iOS)
    private struct AutoPromptKey: Equatable {
        var version: String?
        var sceneActive: Bool
    }

    @ViewBuilder
    private var updateBanner: some View {
        if let countdown = updateInstaller.countdown {
            UpdateCountdownView(remaining: countdown.remaining, held: countdown.held) { updateInstaller.keepOpen() }
        } else if let version = updateChecker.availableVersion {
            UpdateBannerView(version: version, onInstall: installUpdate, onDismiss: { updateChecker.dismiss() })
        }
    }

    private func installUpdate() {
        guard let url = updateChecker.installURL else { return }
        updateChecker.markPrompted()
        updateInstaller.install(url, using: openURL)
    }

    /// Opens the install link of a new version by itself, once per version, as soon as the user
    /// is not in the middle of anything (UpdateAutoPrompt).
    private func promptForUpdateWhenIdle() async {
        while !Task.isCancelled {
            // Nothing to prompt for: don't look at what the user is doing.
            guard autoPromptDecision(blockers: []) != .skip else { return }
            let blockers = await AppActivity.shared.blockers()
            guard !Task.isCancelled else { return }
            switch autoPromptDecision(blockers: blockers) {
            case .skip:
                return
            case .prompt:
                DevLog.event("update.autoPrompt", ["version": updateChecker.availableVersion ?? "nil"])
                installUpdate()
                return
            case .wait:
                try? await Task.sleep(for: .milliseconds(500))
            }
        }
    }

    private func autoPromptDecision(blockers: UpdateBlockers) -> UpdateAutoPrompt.Decision {
        updateChecker.autoPromptDecision(
            sceneActive: scenePhase == .active, installing: updateInstaller.isInstalling, blockers: blockers)
    }
    #else
    private var updateBanner: some View { EmptyView() }
    #endif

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

    /// A task was just created from a task details or fix sheet: open its app's graph on the
    /// current tab's stack, where GraphView refreshes the graph, then centers and highlights the new node.
    private func showCreatedTask(_ task: ClaudioTask) {
        DevLog.event("showInGraph.created", ["task": String(task.id), "app": task.app])
        showInGraph(GraphFocusTarget(createdTask: task))
    }

    /// Opens the target's app graph on the current tab's stack; GraphView centers and highlights the node.
    /// Used after creating a task and by a task's "Show in app graph" link.
    private func showInGraph(_ target: GraphFocusTarget) {
        DevLog.event("showInGraph.start", [
            "target": DevLog.describe(target), "tab": DevLog.describe(selectedTab),
            "focus": DevLog.describe(store.graphFocus),
            "apps": String(store.apps.count), "appListed": String(store.apps.contains { $0.app == target.app }),
            "graph": DevLog.graphState(store, app: target.app), "watched": store.watchedApps.keys.joined(separator: ","),
        ])
        store.graphFocus = target
        pushGraph(target.app)
        DevLog.event("showInGraph.end", [
            "target": DevLog.describe(target), "tab": DevLog.describe(selectedTab),
            "focus": DevLog.describe(store.graphFocus),
        ])
    }

    /// Opens an app's graph on the current tab's stack without isolating a single task node
    /// (used by taskless question/review cards' "Show in app graph" context menu).
    private func showAppGraph(_ app: String) {
        let trimmed = app.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return }
        store.graphFocus = nil
        pushGraph(trimmed)
    }

    private func pushGraph(_ app: String) {
        switch selectedTab {
        case .cards:
            cardsPath = InboxRoute.path(cardsPath, openingGraph: app)
        case .tasks:
            tasksPath = InboxRoute.path(tasksPath, openingGraph: app)
        case .loops:
            loopsPath = LoopsRoute.path(loopsPath, openingGraph: app)
        case .newTask:
            selectedTab = .tasks
            tasksPath = InboxRoute.path(tasksPath, openingGraph: app)
        }
    }

    private func handleBellSelection(_ notification: BellNotification, tap: PushTap?) {
        if !notification.isRead {
            Task { await store.markBellNotificationRead(notification.id) }
        }
        guard let tap else { return }
        switch tap {
        case .link(let url):
            openLink(url)
        case .screen(let route):
            Task { await openRouteFromBell(route) }
        }
    }

    private func openLink(_ link: URL) {
        #if os(iOS)
        // A new Claudio: same path as the banner's Install button, which quits so iOS can
        // replace the app, and keeps the automatic prompt from raising a second alert.
        if AppQuickAction.installsThisApp(link, infoDictionary: Bundle.main.infoDictionary) {
            updateChecker.suppressAutoPrompt()
            updateChecker.markPrompted()
            updateInstaller.install(link, using: openURL)
            return
        }
        #endif
        openURL(link) { accepted in
            if !accepted { store.notice = "Couldn't open \(link.absoluteString)" }
        }
    }

    private func openRouteFromBell(_ route: PushRoute) async {
        if !hasItem(of: route) {
            try? await store.refresh()
        }
        var question: Question?
        var review: Review?
        switch route {
        case .question(let id):
            question = store.open.first(where: { $0.id == id }) ?? store.answered.first(where: { $0.id == id })
        case .review(let id):
            review = store.review(id: id)
        case .taskDetail:
            break
        }
        let destination = PushDestination.resolve(route, question: question, review: review)
        selectedTab = .tasks
        switch destination {
        case .inbox(let path):
            if !path.isEmpty || tasksSubtab != .inbox { tasksPath = path }
        case .completed(let path):
            tasksPath = path
        }
        tasksSubtab = destination.subtab
    }

    private func hasItem(of route: PushRoute) -> Bool {
        switch route {
        case .question(let id):
            store.open.contains { $0.id == id } || store.answered.contains { $0.id == id }
        case .review(let id):
            store.review(id: id) != nil
        case .taskDetail(let id):
            store.tasks.contains { $0.id == id }
        }
    }

    #if canImport(UIKit)
    private struct PendingPushKey: Equatable {
        var route: PushRoute?
        var connected: Bool
    }

    private struct PendingLinkKey: Equatable {
        var link: URL?
        var active: Bool
    }

    private struct PendingReadKey: Equatable {
        var ids: [Int64]
        var connected: Bool
    }

    private func drainPendingReadNotifications() async {
        let ids = PushManager.shared.pendingReadNotificationIDs
        guard !ids.isEmpty else { return }
        for id in ids {
            if await store.markBellNotificationRead(id) {
                PushManager.shared.pendingReadNotificationIDs.removeAll { $0 == id }
            }
        }
    }

    private func openPendingLink() {
        guard scenePhase == .active, let link = PushManager.shared.pendingLink else { return }
        PushManager.shared.pendingLink = nil
        openLink(link)
    }

    /// Opens the tapped push. When its item is not here and the server cannot be reached, the
    /// route stays pending and the fetch is retried. One that had to wait does not replace what
    /// is being typed or recorded (PushDestination.heldNotice).
    private func openPendingPush() async {
        guard let route = PushManager.shared.pendingRoute else {
            pushAttempt = nil
            return
        }
        // Also started again when the connection comes or goes, so the first try is kept.
        let since = pushAttempt.flatMap { $0.route == route ? $0.since : nil } ?? .now
        pushAttempt = (route, since)
        var failures = 0
        while !hasItem(of: route) {
            do {
                try await store.refresh()
                break
            } catch {
                guard !Task.isCancelled, PushManager.shared.pendingRoute == route else { return }
                failures += 1
                try? await Task.sleep(for: RetryDelay.after(failures: failures))
                guard !Task.isCancelled, PushManager.shared.pendingRoute == route else { return }
            }
        }
        guard !Task.isCancelled, PushManager.shared.pendingRoute == route else { return }
        let waited = PushDestination.hadToWait(since.duration(to: .now))
        var blockers: UpdateBlockers = []
        if waited {
            blockers = await AppActivity.shared.blockers()
            guard !Task.isCancelled, PushManager.shared.pendingRoute == route else { return }
        }
        var question: Question?
        var review: Review?
        switch route {
        case .question(let id):
            question = store.open.first(where: { $0.id == id }) ?? store.answered.first(where: { $0.id == id })
        case .review(let id):
            review = store.review(id: id)
        case .taskDetail:
            break
        }
        // Open questions and reviews open in Tasks › Inbox; answered questions, decided reviews
        // and tasks in Tasks › Completed.
        let destination = PushDestination.resolve(route, question: question, review: review)
        if let held = destination.heldNotice(for: route, waited: waited, blockers: blockers) {
            store.notice = held
        } else {
            selectedTab = .tasks
            switch destination {
            case .inbox(let path):
                // An unknown question leaves the Inbox where it was.
                if !path.isEmpty || tasksSubtab != .inbox { tasksPath = path }
            case .completed(let path):
                tasksPath = path
            }
            tasksSubtab = destination.subtab
        }
        pushAttempt = nil
        PushManager.shared.pendingRoute = nil
    }
    #endif
}

/// The Tasks tab's root: the subtab control over the list it picks (the Inbox outline, the
/// queued tasks, or everything finished), and the screens those lists push. The list is made
/// anew each time its subtab is picked.
struct TasksRootView: View {
    @Binding var subtab: TasksSubtab
    /// See CompletedTasksView.visit.
    var completedVisit = 0
    /// False while a screen is pushed onto the Tasks tab's stack; disables edge-swipe switching
    /// so pushed screens keep the system back gesture.
    var isAtRoot = true
    var onCreated: (ClaudioTask) -> Void = { _ in }
    var onShowInGraph: (GraphFocusTarget) -> Void = { _ in }
    /// A review screen reported a decision: pop review `id` off the path.
    var onReviewClosed: (Int64) -> Void = { _ in }
    @Environment(InboxStore.self) private var store

    var body: some View {
        list
            // An inset, so the list stays the scroll view the navigation bar follows (Completed's
            // pull-down search field).
            .safeAreaInset(edge: .top, spacing: 0) {
                Picker("Tasks", selection: $subtab) {
                    ForEach(TasksSubtab.allCases) { item in
                        Text(item.segmentTitle(
                            inboxAttention: store.attentionCount,
                            unseenCompleted: store.unseenCompletedCount
                        ))
                        .accessibilityLabel(item.segmentAccessibilityLabel(
                            inboxAttention: store.attentionCount,
                            unseenCompleted: store.unseenCompletedCount
                        ))
                        .tag(item)
                    }
                }
                .pickerStyle(.segmented)
                .labelsHidden()
                .padding(.horizontal)
                .padding(.vertical, 8)
                .background(.bar)
            }
            #if os(iOS)
            .tasksSubtabEdgeSwipe(subtab: $subtab, isEnabled: isAtRoot)
            #endif
            .navigationDestination(for: InboxRoute.self) { route in
                switch route {
                // Every row that stands for a task opens the same task details screen.
                case .task(let id), .taskDetail(let id):
                    TaskDetailsView(
                        taskID: id,
                        context: .list,
                        onShowInGraph: onShowInGraph,
                        onFollowUpCreated: onCreated
                    )
                case .question(let q): QuestionDetailView(question: q)
                case .questionGroup(let group): QuestionGroupView(route: group)
                case .review(let id):
                    ReviewScreen(reviewID: id) { onReviewClosed(id) }
                case .appGraph(let app):
                    GraphView(app: app, onCreated: onCreated)
                }
            }
    }

    @ViewBuilder private var list: some View {
        switch subtab {
        case .inbox: OpenInboxList(outline: store.inboxOutline)
        case .queued: QueuedTasksList()
        case .completed: CompletedTasksView(visit: completedVisit)
        }
    }
}

/// The Queued list: the drafts the orchestrator has yet to place, in the order it will, then the
/// approved tasks waiting to run, in running order. Dragging a row (a long press first on iOS)
/// changes the order of its section. Each is one flat list across apps, not one section per project,
/// so what is above always goes first.
struct QueuedTasksList: View {
    /// The Mac split view's selection: rows set it instead of pushing. iOS passes none.
    var selection: Binding<InboxRoute?>? = nil
    @Environment(InboxStore.self) private var store

    var body: some View {
        let tasks = store.queuedTasks
        let placing = store.placementQueue
        SelectableList(selection: listSelection) {
            if !placing.isEmpty { placementSection(placing) }
            if !tasks.isEmpty {
                Section {
                    ForEach(tasks) { task in
                        row(task)
                    }
                    .onMove { source, destination in
                        if let order = QueuedTasks.order(of: tasks, moving: source, to: destination) {
                            store.reorderQueue(order)
                        }
                    }
                    .moveDisabled(tasks.count < 2)
                } header: {
                    Text("Running order")
                } footer: {
                    Text("Drag tasks to change the order. Swipe right to force one past the agent limit. A task that depends on another still waits for it, forced or not.")
                }
            }
        }
        .overlay {
            if tasks.isEmpty && placing.isEmpty {
                ContentUnavailableView(
                    "Nothing queued",
                    systemImage: TasksSubtab.queued.systemImage,
                    description: Text("Approved tasks wait here for their turn to run.")
                )
            }
        }
        .refreshable { try? await store.refresh() }
    }

    /// `selection`, except that a draft put on hold by opening it stays open, and so does a task
    /// approved from its details screen.
    private var listSelection: Binding<InboxRoute?>? {
        guard let selection else { return nil }
        return Binding {
            selection.wrappedValue
        } set: { proposed in
            let current = selection.wrappedValue
            let kept = PlacementQueue.selection(from: current, to: proposed, in: store.tasks)
            selection.wrappedValue = store.detailsApproval.selection(from: current, to: kept, in: store.tasks) { route in
                guard case .taskDetail(let id) = route else { return false }
                return (store.placementQueue + store.queuedTasks).contains { $0.id == id }
            }
        }
    }

    private func placementSection(_ drafts: [ClaudioTask]) -> some View {
        let canReorder = PlacementQueue.canReorder(drafts)
        return Section {
            ForEach(drafts) { task in
                NavigationLink(value: InboxRoute.taskDetail(task.id)) {
                    DraftTaskRow(task: task, projectTitle: store.projectTitle(for: task))
                }
                .moveDisabled(!canReorder || task.beingPlaced)
            }
            .onMove { source, destination in
                if let order = PlacementQueue.order(of: drafts, moving: source, to: destination) {
                    store.reorderPlacement(order)
                }
            }
        } header: {
            Text("Waiting to be placed")
        } footer: {
            Text("The orchestrator puts these in a project one at a time, from the top.\(canReorder ? " Drag them to change the order." : "")")
        }
    }

    /// A queued task's row. Forcing it is offered only while the server lists the trigger
    /// (TaskDisplay.canForceRun): by a right swipe, and by right-click on the Mac or as an
    /// accessibility action on iOS.
    private func row(_ task: ClaudioTask) -> some View {
        let canForce = TaskDisplay.canForceRun(task)
        return NavigationLink(value: InboxRoute.taskDetail(task.id)) {
            DraftTaskRow(task: task, projectTitle: store.projectTitle(for: task))
        }
        .swipeActions(edge: .leading, allowsFullSwipe: true) {
            if canForce { forceButton(task).tint(.orange) }
        }
        #if os(macOS)
        .contextMenu {
            if canForce { forceButton(task) }
        }
        #else
        .accessibilityActions {
            if canForce { forceButton(task) }
        }
        #endif
    }

    private func forceButton(_ task: ClaudioTask) -> some View {
        Button(TaskDisplay.forceRunText, systemImage: "bolt.fill") { force(task) }
    }

    /// Fires `force_run`; a refusal shows the server's message in the notice banner.
    private func force(_ task: ClaudioTask) {
        Task {
            do {
                try await store.fire(TaskDisplay.forceRunTrigger, on: task)
            } catch {
                store.notice = error.localizedDescription
            }
        }
    }
}

/// The Inbox outline: status groups, collapsible app groups beside a vertical status line,
/// and item rows (tasks, documents, taskless questions). Shared by iPhone (`TasksRootView`) and
/// Mac (`MacRootView`); stays a `List` so swiping, selection and keyboard navigation keep working.
struct OpenInboxList: View {
    var outline: InboxOutline
    /// The Mac split view's selection: rows set it instead of pushing. iOS passes none.
    var selection: Binding<InboxRoute?>? = nil
    /// MacWindowState.inboxOpenRequests; iOS passes none.
    var openRequests = 0
    @Environment(InboxStore.self) private var store
    /// Projects whose approval is running: a second approval is ignored until the first finishes.
    @State private var approvingProjects: Set<Int64> = []
    /// Project opened in `VoiceTaskSheet(origin: .projectFeedback(_))` from an inbox row.
    @State private var feedbackTarget: ProjectFeedbackTarget?

    var body: some View {
        SelectableList(selection: listSelection) {
            ForEach(outline.groups) { group in
                InboxStatusHeadingRow(
                    status: group.status,
                    title: group.title,
                    count: group.count,
                    isFirstGroup: group.status == outline.groups.first?.status
                )
                .id("status-\(group.status.rawValue)")
                .listRowInsets(EdgeInsets())
                .listRowSeparator(.hidden)
                .selectionDisabled(true)

                ForEach(group.apps) { app in
                    let isExpanded = store.inboxExpansion.isExpanded(app.key)
                    let visibleItems = store.inboxExpansion.visibleItems(in: app)
                    let lastItemID = visibleItems.last?.id

                    InboxAppGroupRow(
                        statusColor: group.status.outlineColor,
                        name: app.name,
                        count: app.count,
                        isExpanded: isExpanded,
                        onToggle: {
                            withAnimation(.snappy(duration: 0.2)) {
                                store.inboxExpansion.toggle(app.key)
                            }
                        }
                    )
                    .id("app-\(app.key.status.rawValue)-\(app.key.app)")
                    .listRowInsets(EdgeInsets())
                    .listRowSeparator(.hidden)
                    .selectionDisabled(true)

                    ForEach(visibleItems) { item in
                        itemRow(
                            item,
                            statusColor: group.status.outlineColor,
                            showsSeparator: item.id != lastItemID
                        )
                    }
                }
            }
        }
        .listStyle(.plain)
        #if os(iOS)
        .listRowSpacing(0)
        #endif
        .environment(\.defaultMinListRowHeight, 1)
        .overlay {
            if outline.isEmpty {
                ContentUnavailableView("Nothing next", systemImage: "tray")
            }
        }
        // Opening an item from elsewhere (notification, menu bar, command palette) or an already-
        // selected item moving to another group opens its app group so its row is highlighted.
        .onChange(of: RevealInput(
            location: outline.locate(selection?.wrappedValue), request: openRequests
        ), initial: true) { _, input in
            store.inboxExpansion.reveal(input.location, request: input.request)
        }
        .sheet(item: $feedbackTarget) { target in
            VoiceTaskSheet(origin: .projectFeedback(target))
        }
    }

    private struct RevealInput: Equatable {
        var location: InboxOutline.Location?
        var request: Int
    }

    /// `selection`, keeping the detail screen open when its app group closes, when the selected
    /// item moves between groups, or when a task is approved from its details screen.
    private var listSelection: Binding<InboxRoute?>? {
        guard let selection else { return nil }
        return Binding {
            // Map to the row's actual route in this outline so `.taskDetail` vs `.task` (and
            // refreshed question values) highlights the row immediately.
            outline.locate(selection.wrappedValue)?.rowRoute ?? selection.wrappedValue
        } set: { proposed in
            let current = selection.wrappedValue
            // Use the store's live outline, not this view's snapshot: the row may have moved or
            // left since it was drawn.
            let liveOutline = store.inboxOutline
            let kept = store.inboxExpansion.selection(from: current, to: proposed, in: liveOutline)
            selection.wrappedValue = store.detailsApproval.selection(
                from: current, to: kept, in: store.tasks, isListed: liveOutline.lists
            )
        }
    }

    @ViewBuilder
    private func itemRow(
        _ item: InboxOutlineItem,
        statusColor: Color,
        showsSeparator: Bool
    ) -> some View {
        let draftInfo = draftApprovalInfo(for: item)
        let sessionTask = sessionTask(for: item)
        let feedback = item.projectFeedbackTarget { store.projectFeedbackTarget(forTaskID: $0) }

        NavigationLink(value: item.route) {
            VStack(alignment: .leading, spacing: 0) {
                itemBody(item, draftInfo: draftInfo)
                if showsSeparator {
                    Divider()
                        .padding(.leading, InboxOutlineMetrics.railToItemText)
                        .padding(.trailing, InboxOutlineMetrics.trailingMargin)
                        .accessibilityHidden(true)
                }
            }
            .padding(.leading, InboxOutlineMetrics.railColumnWidth)
            .overlay(alignment: .leading) {
                InboxOutlineRail(color: statusColor)
            }
        }
        .navigationLinkIndicatorVisibility(.hidden)
        .listRowInsets(EdgeInsets())
        .listRowSeparator(.hidden)
        #if os(macOS)
        .swipeActions(edge: .leading, allowsFullSwipe: true) {
            if let draftInfo, draftInfo.canApprove {
                Button("Approve", systemImage: "checkmark.circle") { approve(draftInfo.task) }
                    .tint(.green)
            }
        }
        .contextMenu {
            if let draftInfo, draftInfo.canApprove {
                approvalButtons(draftInfo.task, projectTitle: draftInfo.projectTitle)
            } else if let sessionTask {
                CopySessionMenuItem(task: sessionTask)
            }
            if let feedback {
                Button("Give feedback", systemImage: "text.bubble") {
                    feedbackTarget = feedback
                }
            }
        }
        #else
        .contextMenu {
            if let sessionTask {
                CopySessionMenuItem(task: sessionTask)
            }
            if let feedback {
                Button("Give feedback", systemImage: "text.bubble") {
                    feedbackTarget = feedback
                }
            }
        }
        .accessibilityActions {
            if let draftInfo, draftInfo.canApprove {
                approvalButtons(draftInfo.task, projectTitle: draftInfo.projectTitle)
            }
            if let feedback {
                Button("Give feedback") {
                    feedbackTarget = feedback
                }
            }
        }
        #endif
    }

    /// Item body placed to the right of `InboxOutlineRail`. On iOS, `.approveSwipe` wraps only
    /// this view so the status line and hairline separator stay still while a draft slides right.
    @ViewBuilder
    private func itemBody(_ item: InboxOutlineItem, draftInfo: DraftApprovalInfo?) -> some View {
        let content = InboxOutlineItemContent(item: item)
        #if os(iOS)
        if let draftInfo {
            content.approveSwipe(
                isEnabled: draftInfo.canApprove,
                projectName: draftInfo.projectTitle,
                onApproveTask: { approve(draftInfo.task) },
                onApproveProject: draftInfo.task.projectId.map { id in
                    { approveProject(id, app: draftInfo.task.app) }
                }
            )
        } else {
            content
        }
        #else
        content
        #endif
    }

    private struct DraftApprovalInfo {
        var task: ClaudioTask
        var projectTitle: String?
        var canApprove: Bool
    }

    private func draftApprovalInfo(for item: InboxOutlineItem) -> DraftApprovalInfo? {
        guard item.status == .drafts, case .task(let task, let projectTitle) = item.payload else {
            return nil
        }
        return DraftApprovalInfo(
            task: task,
            projectTitle: projectTitle,
            canApprove: TaskDisplay.canSwipeApprove(task)
        )
    }

    /// The task whose session name can be copied from the context menu: Needs review, Waiting for
    /// your answer, Running, and Completing tasks with a session.
    private func sessionTask(for item: InboxOutlineItem) -> ClaudioTask? {
        switch (item.status, item.payload) {
        case (.needsReview, .task(let task, _)),
             (.running, .task(let task, _)),
             (.completing, .task(let task, _)):
            return task.resumeSessionLabel != nil ? task : nil
        case (.waitingForAnswer, .taskGroup(let group, _)):
            guard let task = group.task, task.resumeSessionLabel != nil else { return nil }
            return task
        default:
            return nil
        }
    }

    /// "Approve", and "Approve project" when the task has one: the Mac's right-click menu and
    /// the iPhone's VoiceOver actions.
    @ViewBuilder
    private func approvalButtons(_ task: ClaudioTask, projectTitle: String?) -> some View {
        Button("Approve", systemImage: "checkmark.circle") { approve(task) }
        if let projectID = task.projectId {
            Button(
                projectTitle.map { "Approve project \($0)" } ?? "Approve project",
                systemImage: "checkmark.rectangle.stack"
            ) { approveProject(projectID, app: task.app) }
        }
    }

    /// Approves every draft of the project the Inbox holds, also one listed under its open
    /// questions; the store then refetches the tasks, so the whole cluster leaves Drafts. A failure
    /// shows in the notice banner. Does nothing while the project's approval is already running.
    private func approveProject(_ projectID: Int64, app: String) {
        guard approvingProjects.insert(projectID).inserted else { return }
        let shown = store.tasks.draftTaskIDs(inProject: projectID)
        Task {
            defer { approvingProjects.remove(projectID) }
            do {
                try await store.approveProject(projectID, app: app, taskIDs: shown)
            } catch {
                store.notice = error.localizedDescription
            }
        }
    }

    /// Fires `approve` for one task; a refusal shows the server's message in the
    /// notice banner (the store has already rendered the task the server sent back).
    private func approve(_ task: ClaudioTask) {
        Task {
            do {
                try await store.fire(TaskDisplay.approveTrigger, on: task)
            } catch {
                store.notice = error.localizedDescription
            }
        }
    }
}

/// A List that drives `selection` when it is given one, so in a NavigationSplitView its
/// NavigationLink(value:) rows select instead of pushing (the Mac window). Without one it is a
/// plain List whose links push (iOS).
struct SelectableList<Selection: Hashable, Content: View>: View {
    var selection: Binding<Selection?>?
    @ViewBuilder var content: Content

    var body: some View {
        if let selection {
            List(selection: selection) { content }
        } else {
            List { content }
        }
    }
}

/// The Completed list: done tasks, answered questions and reviewed (decided or
/// superseded) documents. A filter menu beside the search field (remembered under
/// CompletedFilter.storageKey) picks All, one mixed list newest first with each row tagged by
/// its kind, or only one kind. Done tasks load a page at a time as the last row scrolls into
/// view; the list's rows and order come from CompletedList.items. "Group by project" in the
/// same menu (on by default) shows the done tasks in one section per project, ordered by each
/// project's newest task (CompletedGrouping.sections); a search always shows the flat list.
///
/// Search: the field sits in the navigation bar drawer with `.automatic` display mode, so it
/// is tucked under the large title and a short pull-down reveals it; pulling further, past the
/// refresh threshold, is the List's own pull to refresh. Both are UIKit's scroll view gestures,
/// so they never fight. A non-blank query swaps in the server-ranked task results
/// (store.completedSearch) and matches questions and documents locally; clearing it brings
/// back the normal list scrolled where it was.
struct CompletedTasksView: View {
    /// The Mac split view's selection: rows set it instead of pushing. iOS passes none.
    var selection: Binding<InboxRoute?>? = nil
    /// Changes on every visit, for a container that keeps this view alive between visits (the
    /// iOS tabs). A new view, as the Mac makes each time, is a new visit by itself.
    var visit = 0
    @Environment(InboxStore.self) private var store
    @AppStorage(CompletedFilter.storageKey) private var storedFilter = CompletedFilter.all.rawValue
    /// "Group by project" in the filter menu; on until switched off (CompletedGrouping).
    @AppStorage(CompletedGrouping.storageKey) private var groupByProject = CompletedGrouping.isOn(stored: nil)
    @State private var searchText = ""
    /// Normal-list task rows on screen, and the top one when a search started (to scroll back to).
    @State private var visibleFeedIDs: Set<Int64> = []
    @State private var feedAnchorID: Int64?
    /// Where the "New" divider is during this visit.
    @State private var divider = CompletedDividerVisit()
    /// A pull to refresh is running: the visit it started waits for its rows.
    @State private var reloading = false

    /// Everything that can move the divider; each change places it again (placeDivider).
    private struct DividerInput: Equatable {
        struct Rows: Equatable {
            /// nil for the flat list.
            var section: String?
            var items: [String]
        }
        var visit: Int
        var ready: Bool
        var settled: Bool
        var rows: [Rows]
    }

    private var filter: CompletedFilter { CompletedFilter(stored: storedFilter) }

    /// Puts the store's active query in the field unless the field already means it (a
    /// trailing space while typing a second word is kept).
    private func syncSearchText(to query: String) {
        if (CompletedSearch.normalizedQuery(searchText) ?? "") != query { searchText = query }
    }

    var body: some View {
        let searching = store.completedSearch.isActive
        let feed = searching ? store.completedSearch.results : store.completed
        let items = CompletedList.items(
            filter: filter,
            tasks: feed.tasks,
            tasksHaveMore: feed.hasMore,
            questions: store.answered,
            reviews: store.answeredReviews,
            query: searching ? store.completedSearch.query : ""
        )
        let sections: [CompletedSection]? =
            CompletedGrouping.applies(isOn: groupByProject, filter: filter, searching: searching)
            ? CompletedGrouping.sections(items) { store.projectTitle(for: $0) }
            : nil
        let lastTaskRow = sections.flatMap(CompletedGrouping.lastTaskID(in:))
        let dividerInput = DividerInput(
            visit: divider.number,
            ready: store.completed.loaded && !searching,
            settled: store.isCurrent && !reloading,
            rows: sections?.map { .init(section: $0.id, items: $0.items.map(\.id)) }
                ?? [.init(section: nil, items: items.map(\.id))]
        )
        ScrollViewReader { proxy in
            SelectableList(selection: selection) {
                if let sections {
                    ForEach(sections) { section in
                        Section {
                            ForEach(section.items) { item in
                                itemRow(
                                    item,
                                    searching: searching,
                                    lastTaskRow: lastTaskRow,
                                    showApp: section.showsAppOnRows
                                )
                            }
                        } header: {
                            if let title = section.title {
                                CompletedSectionHeader(
                                    title: title,
                                    dividerAbove: divider.isLine(aboveSection: section.id)
                                )
                            }
                        }
                    }
                } else {
                    ForEach(items) { item in
                        itemRow(
                            item,
                            searching: searching,
                            dividerAbove: !searching && divider.isLine(aboveRow: item.id)
                        )
                    }
                }
                if filter.showsTasks {
                    footer(feed) {
                        if searching { await store.retryCompletedSearch() } else { await store.retryCompleted() }
                    }
                }
            }
            .overlay { emptyState(items: items, feed: feed, searching: searching) }
            .onChange(of: searching) { wasSearching, isSearching in
                if isSearching {
                    feedAnchorID = CompletedSearch.topVisible(in: store.completed.tasks, visible: visibleFeedIDs)
                } else if wasSearching, let id = feedAnchorID {
                    feedAnchorID = nil
                    Task { @MainActor in proxy.scrollTo("task-\(id)", anchor: .top) }
                }
            }
            .onChange(of: visit) { divider.begin() }
            // Another server's list starts over.
            .onChange(of: store.completed.loaded) { _, loaded in
                if !loaded { divider.begin() }
            }
            .onChange(of: store.markAllViewedGen) { divider.begin() }
            .onChange(of: dividerInput, initial: true) { _, input in
                placeDivider(input, items: items, sections: sections)
            }
        }
        #if os(iOS)
        .searchable(
            text: $searchText,
            placement: .navigationBarDrawer(displayMode: .automatic),
            prompt: filter.searchPrompt
        )
        // Searching keeps the navigation bar, so the plug and the three-dot menu stay visible.
        .searchPresentationToolbarBehavior(.avoidHidingContent)
        #else
        .searchable(text: $searchText, placement: .toolbar, prompt: filter.searchPrompt)
        #endif
        .onChange(of: searchText) { store.setCompletedSearchText(searchText) }
        // The search outlives this view (store.completedSearch): coming back shows its query.
        .onAppear { syncSearchText(to: store.completedSearch.query) }
        #if os(macOS)
        // The ⌘K palette drives the same search.
        .onChange(of: store.completedSearch.query) { _, query in syncSearchText(to: query) }
        #endif
        .toolbar {
            #if os(iOS)
            ToolbarItem(placement: .topBarLeading) { filterMenu }
            #else
            ToolbarItem(placement: .navigation) { filterMenu }
            #endif
        }
        .task { await store.loadCompletedIfNeeded() }
        .refreshable {
            if store.completedSearch.isActive {
                await store.reloadCompletedSearch()
                try? await store.refresh()
            } else {
                reloading = true
                defer { reloading = false }
                divider.begin()
                await store.reloadCompleted()
                try? await store.refresh()
            }
        }
    }

    /// Places the "New" divider for the rows now listed. A search leaves it alone.
    /// `sections` is nil for the flat list.
    private func placeDivider(_ input: DividerInput, items: [CompletedItem], sections: [CompletedSection]?) {
        guard input.ready else { return }
        let isNew = { (task: ClaudioTask) in store.completedRowState(task) == .unseen }
        let markedHere = { (task: ClaudioTask) in store.wasMarkedHere(task.id) }
        if let sections {
            divider.update(grouped: sections, settled: input.settled, isNew: isNew, markedHere: markedHere)
        } else {
            divider.update(flat: items, settled: input.settled, isNew: isNew, markedHere: markedHere)
        }
    }

    /// The filter picker: a filter icon (filled while a filter other than All is on).
    private var filterMenu: some View {
        Menu {
            Picker("Show", selection: $storedFilter) {
                ForEach(CompletedFilter.allCases, id: \.self) { f in
                    Label(f.title, systemImage: f.systemImage).tag(f.rawValue)
                }
            }
            Toggle(isOn: $groupByProject) {
                Label("Group by project", systemImage: "folder")
            }
            if store.unseenCompletedCount > 0 {
                Divider()
                Button {
                    store.markAllCompletedViewed()
                } label: {
                    Label("Mark all as read", systemImage: "checkmark.circle")
                }
            }
        } label: {
            Image(systemName: filter == .all
                ? "line.3.horizontal.decrease.circle"
                : "line.3.horizontal.decrease.circle.fill")
                .accessibilityLabel("Filter")
                .accessibilityValue(filter.title)
        }
    }

    /// One row; in All each row is tagged with its kind. Row ids match CompletedItem.id, so
    /// scrollTo takes "task-<id>". `lastTaskRow` is the grouped list's last task row (it loads
    /// the next page); nil in the flat list, where that is the oldest task. `dividerAbove`
    /// draws the "New" divider directly above the row (flat list only: the grouped list has it
    /// in a section header).
    @ViewBuilder
    private func itemRow(
        _ item: CompletedItem,
        searching: Bool,
        lastTaskRow: Int64? = nil,
        showApp: Bool = true,
        dividerAbove: Bool = false
    ) -> some View {
        if dividerAbove { CompletedNewDividerLine().listRowSeparator(.hidden) }
        let tagged = filter == .all
        switch item {
        case .task(let task):
            let rowState = store.completedRowState(task)
            let wash = CompletedRowWash.of(
                taskID: task.id,
                kind: task.taskKind,
                state: rowState,
                selection: selection?.wrappedValue
            )
            NavigationLink(value: InboxRoute.taskDetail(task.id)) {
                CompletedTaskRow(
                    task: task,
                    projectTitle: store.projectTitle(for: task),
                    state: rowState,
                    kindTag: tagged ? .tasks : nil,
                    showApp: showApp,
                    onViewed: { store.markViewed(task) }
                )
            }
            .listRowBackground(wash.backgroundColor)
            .id(item.id)
            .onAppear {
                if searching {
                    store.completedSearchRowAppeared(task.id)
                } else {
                    visibleFeedIDs.insert(task.id)
                    store.completedRowAppeared(task.id, lastRow: lastTaskRow)
                }
            }
            .onDisappear { if !searching { visibleFeedIDs.remove(task.id) } }
        case .question(let q):
            NavigationLink(value: InboxRoute.question(q)) {
                QuestionRow(question: q, kindTag: tagged ? .questions : nil)
            }
            .id(item.id)
        case .review(let review):
            NavigationLink(value: InboxRoute.review(review.id)) {
                ReviewRow(review: review, kindTag: tagged ? .documents : nil)
            }
            .id(item.id)
            .swipeActions {
                Button(role: .destructive) {
                    Task { try? await store.deleteReview(review) }
                } label: { Label("Delete", systemImage: "trash") }
            }
            #if os(macOS)
            .contextMenu {
                Button("Delete", systemImage: "trash", role: .destructive) {
                    Task { try? await store.deleteReview(review) }
                }
            }
            #endif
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

    /// Shown once nothing is listed and, for filters that list tasks, the feed has settled.
    @ViewBuilder
    private func emptyState(items: [CompletedItem], feed: CompletedFeed, searching: Bool) -> some View {
        let settled = !filter.showsTasks || (feed.loaded && feed.error == nil && !feed.isLoading)
        if items.isEmpty, settled {
            ContentUnavailableView(
                filter.emptyTitle(searching: searching),
                systemImage: searching ? "magnifyingglass" : filter.systemImage
            )
        }
    }
}

/// A small tag naming a Completed row's kind (Task, Question, Document), shown in the All list.
struct CompletedKindTag: View {
    var kind: CompletedFilter

    private var text: String {
        switch kind {
        case .questions: "Question"
        case .documents: "Document"
        default: "Task"
        }
    }

    var body: some View {
        Label(text, systemImage: kind.systemImage)
            .labelStyle(.rowTag)
            .font(.caption2)
            .foregroundStyle(.secondary)
            .lineLimit(1)
            .fixedSize()
            .padding(.horizontal, 6)
            .padding(.vertical, 1)
            .background(.secondary.opacity(0.12), in: .capsule)
            .accessibilityLabel(text)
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
    /// Unseen rows sit above the list's "New" divider; opened rows are drawn slightly muted.
    var state: CompletedRowState = .unopened
    /// The kind tag the mixed All list shows; nil elsewhere.
    var kindTag: CompletedFilter?
    /// False when the section header already names the app (a project group).
    var showApp: Bool = true
    /// Called once an unseen row has stayed on screen for ViewedTasks.dwell.
    var onViewed: () -> Void = {}

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(TaskDisplay.title(for: task, projectTitle: projectTitle))
                .font(.headline)
                .lineLimit(2)
            TaskSubtitle(task: task, projectTitle: projectTitle)
            HStack(spacing: 6) {
                if let kindTag { CompletedKindTag(kind: kindTag) }
                LoopTag(task: task)
                if showApp {
                    Text(task.app)
                        .font(.caption)
                        .foregroundStyle(.secondary)
                }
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
        .opacity(state.opacity)
        .accessibilityValue(state.accessibilityValue ?? "")
        // Counts the row as viewed after it stays on screen for the dwell; leaving the screen
        // cancels it, so rows flicked past stay new.
        .task(id: task.id) {
            guard state == .unseen else { return }
            do { try await Task.sleep(for: ViewedTasks.dwell) } catch { return }
            onViewed()
        }
    }
}

/// The Completed list's "New" divider: a thin accent rule labeled like Slack's new-messages
/// line, marking where the tasks not seen yet end and already-seen ones begin
/// (CompletedDividerVisit). A row of the flat list, or part of a CompletedSectionHeader; its font
/// and color are its own, so it looks the same in both.
struct CompletedNewDividerLine: View {
    var body: some View {
        VStack(alignment: .trailing, spacing: 2) {
            Text("NEW")
                .font(.caption2.weight(.bold))
                .foregroundStyle(.tint)
            Rectangle()
                .fill(.tint)
                .frame(height: 1)
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("New since last visit")
    }
}

/// A project section's header in the Completed list: its name, under the "New" divider when the
/// projects with new tasks end right above it.
struct CompletedSectionHeader: View {
    var title: String
    var dividerAbove: Bool

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            if dividerAbove { CompletedNewDividerLine() }
            Text(title)
        }
        .textCase(nil)
    }
}

/// A queued task (or draft waiting to be placed): its title, subtitle, app and status, tagged when
/// it waits for the user's approval.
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
                ForcedTag(task: task)
                NeedsApprovalTag(task: task)
                LoopTag(task: task)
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
                .labelStyle(.rowTag)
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

/// "Forced" on a queued or running task the user forced past the agent limit. Nothing otherwise.
struct ForcedTag: View {
    var task: ClaudioTask

    var body: some View {
        if task.forced {
            Label(TaskDisplay.forcedText, systemImage: "bolt.fill")
                .labelStyle(.rowTag)
                .font(.caption2.weight(.semibold))
                .foregroundStyle(.orange)
                .padding(.horizontal, 6)
                .padding(.vertical, 2)
                .background(.orange.opacity(0.16), in: Capsule())
                .lineLimit(1)
                .fixedSize()
                .accessibilityLabel("Forced past the agent limit")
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
                .labelStyle(.rowTag)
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
/// (TaskDisplay.isAwaitingOrchestrator), in ProjectNameLabel's style, or "Being placed" while its
/// pass runs. Nothing otherwise.
struct AwaitingOrchestratorTag: View {
    var task: ClaudioTask

    var body: some View {
        if TaskDisplay.isAwaitingOrchestrator(task) {
            let placing = task.beingPlaced
            Label(placing ? TaskDisplay.beingPlacedText : TaskDisplay.awaitingOrchestratorText,
                  systemImage: placing ? "sparkles" : "hourglass")
                .labelStyle(.rowTag)
                .font(.caption2)
                .foregroundStyle(placing ? AnyShapeStyle(.purple) : AnyShapeStyle(.secondary))
                .lineLimit(1)
                .fixedSize()
                .padding(.horizontal, 6)
                .padding(.vertical, 1)
                .background((placing ? Color.purple : .secondary).opacity(0.12), in: .capsule)
                .accessibilityLabel(placing ? "The orchestrator is placing it now" : "Not placed in a project yet")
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

/// One review in the Inbox or the Completed list: document icon, title, app, version, annotations.
/// A revising review shows a spinner (an agent is on it); a decided one shows its decision.
struct ReviewRow: View {
    var review: Review
    /// The kind tag the Completed list's mixed All list shows; nil elsewhere.
    var kindTag: CompletedFilter?

    var body: some View {
        HStack(alignment: .top, spacing: 10) {
            Image(systemName: "doc.text").foregroundStyle(.secondary)
            VStack(alignment: .leading, spacing: 4) {
                Text(review.title).lineLimit(2)
                HStack(spacing: 6) {
                    if let kindTag { CompletedKindTag(kind: kindTag) }
                    Text(review.label)
                    Text("v\(review.version)")
                    if review.annotationCount > 0 {
                        Label("\(review.annotationCount)", systemImage: "text.bubble")
                            .labelStyle(.rowTag)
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
    /// The kind tag the Completed list's mixed All list shows; nil elsewhere.
    var kindTag: CompletedFilter?

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack {
                if let kindTag { CompletedKindTag(kind: kindTag) }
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
    var onChangeLog: () -> Void
    /// iOS only: the Mac shows Statistics as a tab of its Settings window.
    var onStatistics: (() -> Void)? = nil
    var onQueue: (() -> Void)? = nil
    /// Mac only: iOS lists use pull-to-refresh.
    var onRefresh: (() -> Void)? = nil
    var body: some View {
        Menu {
            Button("Settings", systemImage: "gear", action: onSettings)
            Button("Change Log", systemImage: "doc.text", action: onChangeLog)
            if let onStatistics {
                Button("Statistics", systemImage: "chart.bar.xaxis", action: onStatistics)
            }
            if let onQueue {
                Button("Orchestrator Queue", systemImage: "list.bullet.rectangle", action: onQueue)
            }
            if let onRefresh {
                Button("Refresh", systemImage: "arrow.clockwise", action: onRefresh)
            }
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
