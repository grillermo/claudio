import Foundation
import ClaudioCore
import Observation
#if os(iOS)
import UIKit
#endif

/// Claudio's state: open and answered cards, kept in sync over the WebSocket.
/// Everything is refetched on every (re)connect, so a missed event heals itself.
@MainActor @Observable
final class InboxStore {
    var open: [Question] = []
    var answered: [Question] = []
    /// Every review the server lists (open, revising, decided, superseded), kept in sync by review.* events.
    var reviews: [Review] = [] {
        didSet { sortApps() }
    }
    var apps: [AppSummary] = []
    /// Every non-cancelled task, so the Inbox can show the task of each open question.
    var tasks: [ClaudioTask] = [] {
        didSet { sortApps() }
    }
    /// The Queued list's order from a drag the server has not confirmed yet; nil otherwise.
    private(set) var queuedOrder: [Int64]?
    /// The same for the drafts waiting to be placed.
    private(set) var placementOrder: [Int64]?
    /// Which app groups of the Inbox outline are collapsed, persisted across relaunches and server changes.
    var inboxExpansion = InboxExpansion(storage: UserDefaults.standard)
    /// The tasks approved from their details screen, which stays open.
    private(set) var detailsApproval = DetailsApproval()
    /// The Completed list: done tasks loaded a page at a time, newest first.
    var completed = CompletedFeed()
    /// The Completed list's search: its query and ranked results, apart from `completed`.
    var completedSearch = CompletedSearchState()
    /// The persistent notification bell log and live unread count.
    var bell = BellFeed()
    /// Done tasks whose details were opened on any device; the Completed list mutes them.
    private(set) var seenTaskIDs: Set<Int64> = []
    /// Done tasks whose Completed row stayed on screen for the dwell; they are no longer new.
    private(set) var viewedTaskIDs: Set<Int64> = []
    /// Tasks completed at or before this start as unopened (not new): when this device first
    /// kept marks for the server, or an earlier device did, so old history is not all marked new.
    private(set) var completedStatesBaseline: Date?
    /// Tasks completed at or before this count as viewed (set by "Mark all as read"), so a
    /// backlog past the 2,000-ID cap stays marked across evictions and devices.
    private(set) var completedViewedBefore: Date?
    /// Incremented by "Mark all as read" (local or synced via `viewedBefore`) so an open
    /// `CompletedTasksView` resets its `NEW` divider immediately.
    private(set) var markAllViewedGen = 0
    /// Whether the lists and the seen marks are up to date with the server: false until the first
    /// catch-up, while disconnected, and from returning to the foreground until the refresh ends.
    private(set) var isCurrent = false
    /// Tasks this device marked viewed or opened since launch.
    @ObservationIgnored private var markedHere: Set<Int64> = []
    var graphs: [String: AppGraph] = [:]
    /// Every project across all apps (from GET /api/projects, or synthesized from tasks when an
    /// older server answers 404).
    var projects: [Project] = []
    /// Project titles by id, from loaded graphs, GET /api/projects and GET /api/apps/{app}/projects.
    /// Task rows use them to name a project's deploy task.
    var projectTitles: [Int64: String] = [:]
    /// Active recurring loops, oldest first, kept current by `loop.updated` / `loop.deleted`.
    var loops: [ClaudioLoop] = []
    /// True once `GET /api/loops` answered 404 on the current server; cleared on reconnect/switch.
    private(set) var loopsUnsupported = false
    /// True once the current server's loop list arrived; until then an empty `loops` says nothing.
    private(set) var loopsLoaded = false
    /// The last loop list fetch failed and none has arrived yet.
    private(set) var loopsLoadFailed = false
    /// Bumped per slug by every change to a loop or its run tasks, so an open loop screen reloads.
    private(set) var loopUpdates: [String: Int] = [:]
    /// task.updated events seen per task. The server sends one when a task gains a notification,
    /// which leaves the task itself unchanged, so an open details screen watches this.
    private(set) var taskUpdates: [Int64: Int] = [:]
    /// The apps whose graph is on screen somewhere; events refetch these (watchesGraph).
    @ObservationIgnored var watchedApps = WatchCounter<String>()
    /// A task node to bring into view (one just created); GraphView for its app takes it.
    var graphFocus: GraphFocusTarget? {
        didSet {
            DevLog.event("store.graphFocus", ["from": DevLog.describe(oldValue), "to": DevLog.describe(graphFocus)])
        }
    }
    /// The orchestrator queue, loaded by OrchestratorQueueView; nil until its first load.
    var orchestrateQueue: OrchestrateQueue?
    var queueError: String?
    /// How many screens show the orchestrator queue. Events refetch it only while one does.
    @ObservationIgnored var queueWatchers = 0
    var connected = false
    /// The settings as last heard from the server: events, fetches and saves all write them.
    private(set) var savedModelSettings = SavedSetting<ModelSettings>()
    private(set) var savedAvailableModels = SavedSetting<AvailableModels>()
    private(set) var savedAgentSettings = SavedSetting<AgentSettings>()
    var lastError: String?
    /// A short, non-blocking message shown in a banner over the tabs until dismissed or it times out.
    var notice: String?
    /// Background New Task / Follow-up sends that are in flight or failed for the current server.
    private(set) var pendingTaskSends = PendingTaskSends()
    /// Failed background task sends waiting for Retry, Copy or Dismiss.
    var failedTaskSends: [PendingTaskSend] { pendingTaskSends.failed }
    var serverURL: URL {
        didSet {
            guard serverURL != oldValue else { return }
            // Another server's backlog is not news.
            questionsLoaded = false
            reviewsLoaded = false
            savedModelSettings = SavedSetting()
            savedAvailableModels = SavedSetting()
            savedAgentSettings = SavedSetting()
            // Rows still waiting to be written belong to the old server.
            if viewedFlush != nil { saveViewed(server: oldValue) }
            // Not for the new server; a full sync with the old one sends its marks anyway.
            viewedUnsent = []
            loadSeenMarks()
            loadPendingTaskSends()
            forgetTasks()
        }
    }
    /// Task and question ids mean something else on another server, so no screen may show the old
    /// one's while the new one's are on their way. Fetches still in flight are dropped, also after
    /// switching back.
    private func forgetTasks() {
        tasks = []
        projects = []
        projectsUnsupported = false
        projectsGen &+= 1
        loops = []
        loopsUnsupported = false
        loopsLoaded = false
        loopsLoadFailed = false
        loopUpdates = [:]
        // Rejects the loop fetches in flight. A new FetchOrder would reuse their numbers.
        _ = loopsOrder.accept(loopsOrder.begin())
        loopsState = LoopsListState()
        queuedOrder = nil
        placementOrder = nil
        inboxExpansion.resetReveal()
        detailsApproval = DetailsApproval()
        open = []
        answered = []
        graphs = [:]
        loadedTasks = [:]
        deletedQuestions = []
        isCurrent = false
        markedHere = []
        tasksGen &+= 1
        completedGen &+= 1
        completed = CompletedFeed()
        searchTask?.cancel()
        searchGen &+= 1
        // The query stays; the reconnect loads its results again.
        completedSearch.results = CompletedFeed()
        bellGen &+= 1
        bell = BellFeed()
        syncBadge()
    }

    /// The latest published iOS version, as the server announced it (app.version events).
    private(set) var publishedIOSVersion: String?
    /// Questions deleted while the app runs, so a screen still showing one can say so.
    private(set) var deletedQuestions: Set<Int64> = []
    /// Tasks fetched one by one because no list has them (cancelled ones), and those approved from
    /// their details screen, which must not lose them; kept current by events.
    private(set) var loadedTasks: [Int64: ClaudioTask] = [:]
    /// Bumped by View › Reconnect to Server (Mac); whoever runs `run()` restarts it on a change,
    /// as for a new serverURL.
    private(set) var reconnectToken = 0

    func reconnect() { reconnectToken += 1 }

    /// Not observed: reading `projectCards` still observes the lists it is built from.
    @ObservationIgnored private var projectCardsCache = ProjectCardsCache()
    @ObservationIgnored private var appSyncTask: Task<Void, Never>?
    @ObservationIgnored private var appsGen: UInt64 = 0
    /// Drops the questions of a refresh that ends after a newer one was applied.
    @ObservationIgnored private var cardsOrder = FetchOrder()
    @ObservationIgnored private var changesDuringFetch = ChangesDuringFetch<CardChange>()
    /// Reviews have their own order: their fetch can fail on its own, and syncApps then retries it.
    @ObservationIgnored private var reviewsOrder = FetchOrder()
    /// False until the first list of each kind arrives: what is in those is not news.
    @ObservationIgnored private var questionsLoaded = false
    @ObservationIgnored private var reviewsLoaded = false
    @ObservationIgnored private var tasksGen: UInt64 = 0
    @ObservationIgnored private var projectsGen: UInt64 = 0
    /// True once GET /api/projects answered 404 on the current server; cleared on reconnect/switch.
    @ObservationIgnored private var projectsUnsupported = false
    @ObservationIgnored private var loopsOrder = FetchOrder()
    @ObservationIgnored private var loopsChangesDuringFetch = ChangesDuringFetch<(loop: ClaudioLoop, deleted: Bool)>()
    /// Remembers deleted loops, so that a stale update does not bring one back.
    @ObservationIgnored private var loopsState = LoopsListState()
    /// Bumped by a first-page reload, so a page that was in flight is dropped.
    @ObservationIgnored private var completedGen: UInt64 = 0
    /// Bumped by a bell reload/switch, so a stale bell page in flight is dropped.
    @ObservationIgnored private var bellGen: UInt64 = 0
    /// Bumped by every new search query, so results of an older one are dropped.
    @ObservationIgnored private var searchGen: UInt64 = 0
    /// The debounce sleep and first-page request of the latest query; cancelled by the next.
    @ObservationIgnored private var searchTask: Task<Void, Never>?
    /// seenTaskIDs in the order they were seen, oldest first, as stored in UserDefaults.
    @ObservationIgnored private var seenOrder: [Int64] = []
    /// viewedTaskIDs oldest first, as stored in UserDefaults.
    @ObservationIgnored private var viewedOrder: [Int64] = []
    /// Rows viewed since the last flush, for the server.
    @ObservationIgnored private var viewedUnsent: [Int64] = []
    /// The pending UserDefaults write of viewedOrder; rows scrolled past in a burst share one.
    @ObservationIgnored private var viewedFlush: Task<Void, Never>?
    @ObservationIgnored private var graphOrder: [String: FetchOrder] = [:]
    @ObservationIgnored private var queueSyncTask: Task<Void, Never>?
    /// Which queue result to show, and which fetch started last (only its error is shown).
    @ObservationIgnored private var queueOrder = FetchOrder()
    @ObservationIgnored private var latestQueueFetch = 0
    /// Apps whose projects are being fetched, and project ids already asked for and still
    /// missing, so a gone project does not refetch forever.
    @ObservationIgnored private var projectAppsLoading: Set<String> = []
    @ObservationIgnored private var projectIDsTried: Set<Int64> = []
    /// In-flight background task sends, owned by the store so dismissing the sheet cannot cancel them.
    @ObservationIgnored private var sendTasks: [UUID: Task<Void, Never>] = [:]

    init(serverURL: URL) {
        self.serverURL = serverURL
        PerServerKey.adoptSeenMarks(server: serverURL, in: UserDefaults.standard)
        loadSeenMarks()
        loadPendingTaskSends()
    }

    /// The UserDefaults key of a seen mark for the current server.
    private func markKey(_ name: String) -> String { PerServerKey.of(name, server: serverURL) }

    /// Shows the current server's marks, as kept on this device.
    private func loadSeenMarks() {
        let defaults = UserDefaults.standard
        seenOrder = SeenTasks.decode(defaults.string(forKey: markKey(SeenTasks.storageKey)))
        seenTaskIDs = Set(seenOrder)
        viewedOrder = ViewedTasks.decode(defaults.string(forKey: markKey(ViewedTasks.storageKey)))
        viewedTaskIDs = Set(viewedOrder)
        let baseline = ViewedTasks.baseline(
            stored: defaults.object(forKey: markKey(ViewedTasks.baselineKey)), now: Date()
        )
        completedStatesBaseline = baseline.date
        if baseline.needsSave {
            defaults.set(ViewedTasks.encodeBaseline(baseline.date), forKey: markKey(ViewedTasks.baselineKey))
        }
        completedViewedBefore = ViewedTasks.viewedBefore(
            stored: defaults.object(forKey: markKey(ViewedTasks.viewedBeforeKey))
        )
    }

    /// This device's marks, as the server takes them.
    private var views: TaskViews {
        TaskViews(
            viewed: viewedOrder,
            opened: seenOrder,
            baseline: completedStatesBaseline.map { Int64($0.timeIntervalSince1970) },
            viewedBefore: completedViewedBefore.map { Int64($0.timeIntervalSince1970) }
        )
    }

    /// Adds the marks other devices made, and keeps them for the next launch.
    private func merge(_ others: TaskViews) {
        let current = views
        let merged = current.merging(others)
        guard merged != current else { return }
        let previousViewedBefore = current.viewedBefore ?? 0
        viewedOrder = merged.viewed
        viewedTaskIDs = Set(viewedOrder)
        seenOrder = merged.opened
        seenTaskIDs = Set(seenOrder)
        let defaults = UserDefaults.standard
        defaults.set(ViewedTasks.encode(viewedOrder), forKey: markKey(ViewedTasks.storageKey))
        defaults.set(SeenTasks.encode(seenOrder), forKey: markKey(SeenTasks.storageKey))
        if let baseline = merged.baseline {
            let date = Date(timeIntervalSince1970: TimeInterval(baseline))
            completedStatesBaseline = date
            defaults.set(ViewedTasks.encodeBaseline(date), forKey: markKey(ViewedTasks.baselineKey))
        }
        if let viewedBefore = merged.viewedBefore {
            saveViewedBefore(Date(timeIntervalSince1970: TimeInterval(viewedBefore)))
            if viewedBefore > previousViewedBefore {
                markAllViewedGen &+= 1
            }
        }
    }

    /// Merges both ways with the server. A failure waits for the next connection.
    private func syncViews() async {
        let server = serverURL
        let c = client
        // Another server's task ids mean other tasks, so a reply that outlived a switch is dropped.
        guard let theirs = try? await c.taskViews(), server == serverURL else { return }
        merge(theirs)
        let missing = views.missing(from: theirs)
        if !missing.isEmpty { try? await c.addTaskViews(missing) }
    }

    /// Remembers that the user opened this done task's details.
    func markSeen(_ id: Int64) {
        markedHere.insert(id)
        guard seenOrder.last != id else { return }
        seenOrder = SeenTasks.marking(id, in: seenOrder)
        seenTaskIDs = Set(seenOrder)
        UserDefaults.standard.set(SeenTasks.encode(seenOrder), forKey: markKey(SeenTasks.storageKey))
        // The server the id belongs to, also if the user switches before the request starts.
        let c = client
        Task { try? await c.addTaskViews(TaskViews(opened: [id])) }
    }

    func wasMarkedHere(_ id: Int64) -> Bool { markedHere.contains(id) }

    func isSeen(_ id: Int64) -> Bool { SeenTasks.isSeen(id, in: seenTaskIDs) }

    /// Remembers that this done task's Completed row was on screen for the dwell. The set
    /// changes right away; the UserDefaults write is batched (flushViewed).
    func markViewed(_ task: ClaudioTask) {
        guard completedRowState(task) == .unseen else { return }
        markedHere.insert(task.id)
        viewedOrder = ViewedTasks.marking(task.id, in: viewedOrder)
        viewedTaskIDs = Set(viewedOrder)
        viewedUnsent.append(task.id)
        guard viewedFlush == nil else { return }
        viewedFlush = Task { [weak self] in
            do { try await Task.sleep(for: .seconds(2)) } catch { return }
            self?.flushViewed()
        }
    }

    /// Writes the viewed ids now (also on going to the background) and drops a pending write.
    func flushViewed() {
        saveViewed(server: serverURL)
        guard !viewedUnsent.isEmpty else { return }
        let ids = viewedUnsent
        viewedUnsent = []
        let c = client
        Task { try? await c.addTaskViews(TaskViews(viewed: ids)) }
    }

    /// Marks every unseen done task across all apps as viewed (`.unopened`), advances
    /// `completedViewedBefore`, clears the `NEW` divider via `markAllViewedGen`, and sends one
    /// capped batch to the server. Does not touch `seenTaskIDs` or `markedHere`.
    func markAllCompletedViewed() {
        let unseen = CompletedRowState.unseenTasks(
            in: tasks + completed.tasks,
            opened: seenTaskIDs,
            viewed: viewedTaskIDs,
            baseline: completedStatesBaseline,
            viewedBefore: completedViewedBefore
        )
        guard !unseen.isEmpty else { return }
        let newIDs = unseen.map(\.id)
        let watermarkSeconds = unseen.compactMap(\.completedAt)
            .max()
            .map { Int64($0.timeIntervalSince1970) }
            .flatMap { $0 > 0 ? $0 : nil }

        viewedOrder = ViewedTasks.marking(newIDs, in: viewedOrder)
        viewedTaskIDs = Set(viewedOrder)
        if let watermarkSeconds {
            let candidate = Date(timeIntervalSince1970: TimeInterval(watermarkSeconds))
            saveViewedBefore(completedViewedBefore.map { max($0, candidate) } ?? candidate)
        }
        let toSend = ViewedTasks.marking(newIDs, in: viewedUnsent)
        viewedUnsent = []
        saveViewed(server: serverURL)
        markAllViewedGen &+= 1
        let c = client
        Task { try? await c.addTaskViews(TaskViews(viewed: toSend, viewedBefore: watermarkSeconds)) }
    }

    /// Sets `completedViewedBefore` and persists it for the current server.
    private func saveViewedBefore(_ date: Date) {
        completedViewedBefore = date
        UserDefaults.standard.set(ViewedTasks.encodeBaseline(date), forKey: markKey(ViewedTasks.viewedBeforeKey))
    }

    /// Writes the viewed ids as `server`'s and drops a pending write.
    private func saveViewed(server: URL) {
        viewedFlush?.cancel()
        viewedFlush = nil
        UserDefaults.standard.set(ViewedTasks.encode(viewedOrder),
                                  forKey: PerServerKey.of(ViewedTasks.storageKey, server: server))
    }

    /// The Completed row state of a done task: unseen, unopened or opened.
    func completedRowState(_ task: ClaudioTask) -> CompletedRowState {
        CompletedRowState.of(
            opened: seenTaskIDs.contains(task.id),
            viewed: viewedTaskIDs.contains(task.id),
            baseline: completedStatesBaseline,
            viewedBefore: completedViewedBefore,
            completedAt: task.completedAt
        )
    }

    /// Task edits typed and not saved, kept until they are saved or discarded.
    var keptEdits: DraftBox<TaskEdit> { DraftBox("unsavedTaskEdits", server: serverURL) }

    /// Answers chosen or typed and not sent.
    var keptAnswers: DraftBox<AnswerDraft> { DraftBox("unsentAnswers", server: serverURL) }

    /// Loads one task that no list has. False when it does not exist any more; throws when the
    /// server could not tell (unreachable, or too old to give one task).
    func loadTask(_ id: Int64) async throws -> Bool {
        let server = serverURL
        do {
            let task = try await client.task(id)
            guard server == serverURL else { throw CancellationError() }
            loadedTasks[id] = task
            return true
        } catch let error as APIError where error.statusCode == 404 {
            guard server == serverURL else { throw CancellationError() }
            loadedTasks[id] = nil
            return false
        }
    }

    private var client: APIClient { APIClient(baseURL: serverURL) }

    /// The name of the task's project: its own project_title, else the title from its app's
    /// loaded projects (TaskDisplay.projectName).
    func projectTitle(for task: ClaudioTask) -> String? {
        TaskDisplay.projectName(for: task, fallback: task.projectId.flatMap { projectTitles[$0] })
    }

    func projectFeedbackTarget(for task: ClaudioTask) -> ProjectFeedbackTarget? {
        guard let projectId = task.projectId else { return nil }
        return ProjectFeedbackTarget(
            id: projectId,
            app: task.app,
            title: projectTitle(for: task) ?? ""
        )
    }

    func projectFeedbackTarget(forTaskID id: Int64) -> ProjectFeedbackTarget? {
        guard let task = tasks.first(where: { $0.id == id }) ?? loadedTasks[id] else { return nil }
        return projectFeedbackTarget(for: task)
    }

    /// Fetches the projects of every app with a listed deploy task whose project title is not
    /// known yet. Failures are silent: the row falls back to the title in the prompt.
    private func loadMissingProjectTitles() {
        var apps: Set<String> = []
        for task in tasks + completed.tasks + completedSearch.results.tasks where task.taskKind == .deploy {
            guard let pid = task.projectId, projectTitles[pid] == nil, !projectIDsTried.contains(pid),
                  !projectAppsLoading.contains(task.app) else { continue }
            projectIDsTried.insert(pid)
            apps.insert(task.app)
        }
        for app in apps {
            projectAppsLoading.insert(app)
            Task { [weak self] in
                let projects = try? await self?.client.projects(app: app)
                guard let self else { return }
                self.projectAppsLoading.remove(app)
                self.setProjectTitles(projects ?? [])
            }
        }
    }

    private func setProjectTitles(_ projects: [Project]) {
        var changed = false
        for p in projects where projectTitles[p.id] != p.title {
            projectTitles[p.id] = p.title
            changed = true
        }
        if changed && projectsUnsupported {
            setProjectsIfChanged(ProjectCardBuilder.fallbackProjects(from: tasks, titles: projectTitles))
        }
    }

    /// The open questions and tasks sorted into the sections the Inbox outline is built from.
    var inboxSections: InboxSections {
        InboxSections.group(open: open, tasks: tasks)
    }

    /// The Inbox's three-level outline: status groups, app groups and items, all ordered.
    var inboxOutline: InboxOutline {
        InboxOutline(
            sections: inboxSections,
            pendingReviews: pendingReviews,
            projectName: projectTitle(for:)
        )
    }

    /// Project and standalone cards across all apps for the Cards view: what needs the user first,
    /// then active work (both oldest first), then the rest, newest first.
    /// Built again only when its inputs change (`ProjectCardsCache`).
    var projectCards: [ProjectCard] {
        projectCardsCache.build(
            projects: projects,
            tasks: tasks,
            openQuestions: open,
            reviews: reviews,
            projectTitles: projectTitles
        )
    }

    /// `cards` narrowed to a search and an app, kept until one of them changes.
    func filteredProjectCards(_ cards: [ProjectCard], query: String, app: String?) -> [ProjectCard] {
        projectCardsCache.filter(cards, query: query, app: app)
    }

    /// What needs the user's attention: the number on the Tasks tab, the subindex on the iOS
    /// Inbox subtab and the badge on the Mac sidebar's Inbox.
    var attentionCount: Int {
        inboxSections.attentionCount(reviews: reviews, failedSends: failedTaskSends.count)
    }

    /// Done tasks across all apps whose Completed row has not been seen or opened yet:
    /// the subindex on the iOS Completed subtab and the badge on the Mac sidebar's Completed row.
    var unseenCompletedCount: Int {
        CompletedRowState.unseenCount(
            in: tasks,
            opened: seenTaskIDs,
            viewed: viewedTaskIDs,
            baseline: completedStatesBaseline,
            viewedBefore: completedViewedBefore
        )
    }

    /// Reviews waiting on the user or on a revising agent, newest first.
    var pendingReviews: [Review] { ReviewGrouping.pending(reviews) }
    /// Decided and superseded reviews, newest first.
    var answeredReviews: [Review] { ReviewGrouping.answered(reviews) }

    func review(id: Int64) -> Review? { reviews.first { $0.id == id } }

    /// Open questions plus reviews waiting on the user: the app icon badge.
    var badgeCount: Int { open.count + reviews.filter { $0.status == .open }.count }

    /// Loads the Completed list's first page, replacing the list (first show, pull to refresh).
    func reloadCompleted() async {
        completedGen &+= 1
        await loadCompletedPage(before: nil, generation: completedGen)
    }

    /// Loads the first page unless one already loaded.
    func loadCompletedIfNeeded() async {
        guard !completed.loaded, !completed.isLoading else { return }
        await reloadCompleted()
    }

    /// A Completed row appeared: the last one loads the next page.
    func completedRowAppeared(_ id: Int64, lastRow: Int64? = nil) {
        guard CompletedPaging.shouldLoadMore(appeared: id, lastRow: lastRow, feed: completed) else { return }
        Task { await loadMoreCompleted() }
    }

    /// The retry row: the failed load again (the first page when nothing loaded yet).
    func retryCompleted() async {
        completed.error = nil
        if completed.loaded {
            await loadMoreCompleted()
        } else {
            await reloadCompleted()
        }
    }

    private func loadMoreCompleted() async {
        guard completed.loaded, completed.hasMore, !completed.isLoading, let cursor = completed.cursor else { return }
        await loadCompletedPage(before: cursor, generation: completedGen)
    }

    private func loadCompletedPage(before: String?, generation: UInt64) async {
        completed.isLoading = true
        do {
            let response = try await client.doneTasksPage(limit: CompletedPaging.pageSize, before: before)
            guard generation == completedGen else { return }
            completed = CompletedPaging.apply(response, to: completed, replacing: before == nil)
            loadMissingProjectTitles()
        } catch {
            guard generation == completedGen else { return }
            completed.isLoading = false
            if !(error is CancellationError), (error as? URLError)?.code != .cancelled {
                completed.error = error.localizedDescription
            }
        }
    }

    /// The search field changed: after the debounce, a non-blank query loads its first page of
    /// ranked results (cancelling the request in flight); a blank one goes back to the normal list.
    func setCompletedSearchText(_ text: String) {
        switch CompletedSearch.action(forText: text, activeQuery: completedSearch.query) {
        case .none:
            return
        case .clear:
            searchTask?.cancel()
            searchGen &+= 1
            completedSearch = CompletedSearchState()
        case .search(let query):
            startSearch(query, debounce: true)
        }
    }

    /// Pull to refresh while searching: the current query's first page again, at once.
    func reloadCompletedSearch() async {
        guard completedSearch.isActive else { return }
        startSearch(completedSearch.query, debounce: false)
        await searchTask?.value
    }

    /// A search result row appeared: the last one loads the next page of results.
    func completedSearchRowAppeared(_ id: Int64) {
        guard CompletedPaging.shouldLoadMore(appeared: id, feed: completedSearch.results) else { return }
        let gen = searchGen, query = completedSearch.query, cursor = completedSearch.results.cursor
        Task { await loadSearchPage(query, before: cursor, generation: gen) }
    }

    /// The search retry row: the failed page again (the first one when none loaded).
    func retryCompletedSearch() async {
        guard completedSearch.isActive else { return }
        let results = completedSearch.results
        if results.loaded, results.hasMore, let cursor = results.cursor {
            completedSearch.results.error = nil
            await loadSearchPage(completedSearch.query, before: cursor, generation: searchGen)
        } else {
            startSearch(completedSearch.query, debounce: false)
            await searchTask?.value
        }
    }

    private func startSearch(_ query: String, debounce: Bool) {
        searchTask?.cancel()
        searchGen &+= 1
        let gen = searchGen
        if completedSearch.query != query {
            // A new query: its results start empty, the old ones are for another query.
            completedSearch.results = CompletedFeed()
        }
        completedSearch.query = query
        completedSearch.results.isLoading = true
        completedSearch.results.error = nil
        searchTask = Task { [weak self] in
            if debounce {
                do { try await Task.sleep(for: CompletedSearch.debounce) } catch { return }
            }
            await self?.loadSearchPage(query, before: nil, generation: gen)
        }
    }

    private func loadSearchPage(_ query: String, before: String?, generation: UInt64) async {
        guard generation == searchGen else { return }
        completedSearch.results.isLoading = true
        do {
            let response = try await client.doneTasksPage(limit: CompletedPaging.pageSize, before: before, query: query)
            guard generation == searchGen else { return }
            completedSearch = CompletedSearch.apply(
                response, query: query, to: completedSearch, replacing: before == nil,
                loaded: completed.tasks, projectTitle: { [projectTitles] in $0.projectId.flatMap { projectTitles[$0] } }
            )
            loadMissingProjectTitles()
        } catch {
            guard generation == searchGen else { return }
            completedSearch.results.isLoading = false
            if !(error is CancellationError), (error as? URLError)?.code != .cancelled {
                completedSearch.results.error = error.localizedDescription
            }
        }
    }

    /// Runs until the task is cancelled: open the socket, fetch everything once the server is
    /// sending events, follow them, and reconnect when the socket fails.
    func run() async {
        var catchUp: Task<Void, Never>?
        defer {
            catchUp?.cancel()
            appSyncTask?.cancel()
            queueSyncTask?.cancel()
        }
        var failures = 0
        while !Task.isCancelled {
            do {
                let server = serverURL
                for try await update in client.events() {
                    // What the old server still sends after a switch is not about this one's ids.
                    guard server == serverURL else { break }
                    switch update {
                    case .connected:
                        failures = 0
                        // Beside the loop, so events that arrive during the fetch are applied.
                        catchUp = Task { [weak self] in await self?.catchUpWithServer() }
                    case .event(let event):
                        apply(event)
                    }
                }
            } catch {
                lastError = error.localizedDescription
            }
            catchUp?.cancel()
            connected = false
            isCurrent = false
            failures += 1
            try? await Task.sleep(for: RetryDelay.after(failures: failures))
        }
    }

    /// Fetches after a (re)connection until the questions and app counts arrive; only then is the
    /// app "Connected". Tasks, reviews and graphs that failed are retried in the background.
    private func catchUpWithServer() async {
        var failures = 0
        while !Task.isCancelled {
            do {
                try await refresh()
                guard !Task.isCancelled else { return }
                connected = true
                await syncViews()
                guard !Task.isCancelled else { return }
                isCurrent = true
                // Its rows may have been deleted or renamed meanwhile.
                if completedSearch.isActive { await reloadCompletedSearch() }
                return
            } catch {
                guard !Task.isCancelled else { return }
                lastError = error.localizedDescription
                failures += 1
                try? await Task.sleep(for: RetryDelay.after(failures: failures))
            }
        }
    }

    /// The app is back on screen after being in the background, where it got no events. When the
    /// refresh fails, the reconnection catches up instead.
    func refreshAfterBackground() async {
        do {
            try await refresh()
            await syncViews()
            isCurrent = true
        } catch {}
    }

    /// Call right on returning to the foreground, before refreshAfterBackground.
    func becameStale() { isCurrent = false }

    func refresh() async throws {
        let server = serverURL
        appSyncTask?.cancel()
        let cardsFetch = cardsOrder.begin()
        let fetch = changesDuringFetch.begin()
        let loopsFetch = loopsOrder.begin()
        let loopsChanges = loopsChangesDuringFetch.begin()
        var ended = false
        // A refresh that threw or was cancelled brings nothing, so it gives back the background
        // sync it cancelled above. The next refresh cancels that again.
        defer {
            if !ended {
                _ = changesDuringFetch.end(fetch)
                _ = loopsChangesDuringFetch.end(loopsChanges)
                scheduleAppSync()
            }
        }
        let listGen = nextAppsGen()
        async let o = client.questions(status: "open")
        async let a = client.questions(status: "answered")
        async let fetchedApps = client.apps()
        let tGen = nextTasksGen()
        // Optional: a failed tasks fetch only costs the task titles, never the questions.
        async let fetchedTasks: [ClaudioTask]? = try? client.tasks()
        let pGen = nextProjectsGen()
        // Optional too: a 404 falls back to task metadata, and a transient error retries in syncApps.
        async let fetchedProjects = Self.fetchAllProjects(using: client)
        // Optional too: an old server or a failed fetch never costs the questions.
        let reviewsFetch = reviewsOrder.begin()
        async let fetchedReviews: [Review]? = try? client.reviews()
        let bGen = nextBellGen()
        let bellWasLoaded = bell.loaded
        async let fetchedBell = Self.fetchBellPage(using: client, limit: bellWasLoaded ? BellPaging.pageSize : 1)
        // Optional too, like the projects.
        async let fetchedLoops = Self.fetchLoops(using: client)
        let (openList, answeredList, appList) = try await (o, a, fetchedApps)
        let (taskList, projectsResult, reviewList, bellResult) = await (fetchedTasks, fetchedProjects, fetchedReviews, fetchedBell)
        let loopsResult = await fetchedLoops
        try Task.checkCancellation()
        // The old server's lists: its cards are not this one's, and its backlog is not news.
        guard server == serverURL else { throw CancellationError() }
        applyBellRefresh(bellResult, loaded: bellWasLoaded, generation: bGen)
        setApps(appList, generation: listGen)
        if let taskList {
            setTasks(taskList, generation: tGen)
        } else {
            scheduleAppSync()
        }
        if !applyProjectsFetch(projectsResult, generation: pGen) {
            scheduleAppSync()
        }
        ended = true
        let missed = changesDuringFetch.end(fetch)
        let missedLoops = loopsChangesDuringFetch.end(loopsChanges)
        if !applyLoopsFetch(loopsResult, orderToken: loopsFetch, missed: missedLoops) {
            scheduleAppSync()
        }
        let known = knownCards // before the lists are replaced
        var newQuestions = false, newReviews = false // whether what they add is news
        let showCards = cardsOrder.accept(cardsFetch) // else newer lists are on screen
        if showCards {
            newQuestions = questionsLoaded
            questionsLoaded = true
            open = openList
            answered = answeredList
            // Listed, so not deleted after all (one 404 is not proof).
            deletedQuestions.subtract((openList + answeredList).map(\.id))
        }
        var showReviews = false
        if let reviewList {
            showReviews = reviewsOrder.accept(reviewsFetch)
            if showReviews {
                newReviews = reviewsLoaded
                reviewsLoaded = true
                reviews = reviewList
            }
        } else {
            reviewsOrder.fail(reviewsFetch)
            scheduleAppSync()
        }
        // Only on the lists just replaced: a list from a newer fetch must not go back in time.
        for change in missed where change.isReview ? showReviews : showCards { apply(change) }
        // After the replay: a card deleted or answered during the fetch is not announced.
        notifyMissed(questions: newQuestions ? open : [], reviews: newReviews ? reviews : [], known: known)
        syncBadge()
        if await !fetchGraphs(watchedApps.keys) { scheduleAppSync() }
        // Cancelled by a disconnect: leave its error on screen. The lists above are complete, and
        // a graph that was not fetched is left to the app sync.
        try Task.checkCancellation()
        guard server == serverURL else { throw CancellationError() }
        if queueWatchers > 0 {
            scheduleQueueSync()
        }
        if !completed.loaded, !completed.isLoading {
            Task { await loadCompletedIfNeeded() }
        }
        lastError = nil
    }

    func syncDeviceToken(_ token: String, environment: String) async {
        #if canImport(UIKit)
        let platform = "ios"
        #else
        let platform = "macos"
        #endif
        do {
            try await client.registerDevice(
                DeviceRegistration(token: token, environment: environment, platform: platform)
            )
            #if canImport(UIKit)
            PushManager.shared.lastRegistrationError = nil
            #endif
        } catch {
            #if canImport(UIKit)
            PushManager.shared.lastRegistrationError = error.localizedDescription
            #endif
        }
    }

    func send(_ draft: AnswerDraft, for question: Question) async throws -> AnswerResult {
        let server = serverURL
        do {
            let result = try await client.answer(question.id, draft.answer(for: question))
            switch result {
            case .saved(let q), .alreadyAnswered(let q):
                if server == serverURL { receive(.question(q)) }
            }
            return result
        } catch let error as APIError where error.statusCode == 404 {
            // Deleted while this app was not listening: the screen keeps the text to copy.
            if server == serverURL { receive(.questionDeleted(question.id)) }
            throw error
        }
    }

    /// Deletes an answered question, drops its card, and refreshes the lists.
    func deleteReview(_ r: Review) async throws {
        guard ReviewGrouping.canDelete(r) else { return }
        try await client.deleteReview(r.id)
        receive(.review(r, deleted: true))
    }

    func deleteQuestion(_ q: Question) async throws {
        let server = serverURL
        do {
            try await client.deleteQuestion(q.id)
        } catch let error as APIError where error.statusCode == 404 {
            // Already deleted on another device.
        }
        // The id means another question on another server.
        guard server == serverURL else { return }
        receive(.questionDeleted(q.id))
        scheduleAppSync()
        try? await refresh()
    }

    /// A question or review that changed, by an event or by this app's own request.
    private enum CardChange {
        case question(Question)
        case questionDeleted(Int64)
        case review(Review, deleted: Bool)

        var isReview: Bool {
            if case .review = self { true } else { false }
        }
    }

    /// Records the change for a list fetch in flight, then shows it.
    private func receive(_ change: CardChange) {
        changesDuringFetch.record(change)
        apply(change)
    }

    private func apply(_ change: CardChange) {
        switch change {
        case .question(let q): show(q)
        case .questionDeleted(let id):
            deletedQuestions.insert(id)
            remove(questionID: id)
        case .review(let r, let deleted): reviews = ReviewGrouping.apply(r, deleted: deleted, to: reviews)
        }
    }

    func apply(_ event: ServerEvent) {
        #if os(macOS)
        MacNotifier.shared.handle(event)
        #endif
        // The same version comes with every heartbeat; only a change is news.
        if let version = event.iosVersion, version != publishedIOSVersion {
            publishedIOSVersion = version
        }
        if let s = event.settings { savedModelSettings.received(s) }
        if let m = event.availableModels { savedAvailableModels.received(m) }
        if let a = event.agentSettings { savedAgentSettings.received(a) }
        if let r = event.review {
            receive(.review(r, deleted: ReviewGrouping.isDeletion(event)))
            syncBadge()
        }
        if QuestionDeletion.isDeletion(event), let q = event.question {
            receive(.questionDeleted(q.id))
        } else if let q = event.question {
            receive(.question(q))
        }
        if let v = event.taskViews { merge(v) }
        bell = BellPaging.apply(event: event, to: bell)
        if let loop = event.loop {
            receive(loop, deleted: LoopsListState.isDeletion(event))
            if !loopsState.isDeleted(loop.id) { loopUpdates[loop.slug, default: 0] += 1 }
        }
        if let t = event.task {
            if let slug = t.loopSlug, !slug.isEmpty { loopUpdates[slug, default: 0] += 1 }
            if event.type == "task.updated" { taskUpdates[t.id, default: 0] += 1 }
            if loadedTasks[t.id] != nil { loadedTasks[t.id] = event.type == "task.deleted" ? nil : t }
            completed = CompletedPaging.apply(event: t, deleted: event.type == "task.deleted", to: completed)
            completedSearch = CompletedSearch.apply(event: t, deleted: event.type == "task.deleted", to: completedSearch)
        }
        // Any task, dependency, or question event may affect app counts and the open graph, and a pass
        // that starts or ends the draft being placed.
        if event.task != nil || event.dependency != nil || event.question != nil || event.orchestrateJob != nil {
            scheduleAppSync()
        }
        // orchestrate.* events change the queue; a new task can join a queued job.
        if queueWatchers > 0, event.orchestrateJob != nil || event.task != nil {
            scheduleQueueSync()
        }
    }

    private enum LoopsFetch: Sendable {
        case loaded([ClaudioLoop])
        case unsupported
        case failed
    }

    nonisolated private static func fetchLoops(using c: APIClient) async -> LoopsFetch {
        do {
            if let list = try await c.loops() {
                return .loaded(list)
            }
            return .unsupported
        } catch {
            return .failed
        }
    }

    /// False when the fetch failed and should be retried.
    private func applyLoopsFetch(
        _ result: LoopsFetch,
        orderToken: Int,
        missed: [(loop: ClaudioLoop, deleted: Bool)]
    ) -> Bool {
        switch result {
        case .loaded(let list):
            guard loopsOrder.accept(orderToken) else { return true }
            loopsUnsupported = false
            loopsLoaded = true
            loopsLoadFailed = false
            var merged = loopsState.excludingDeleted(list)
            for change in missed {
                merged = loopsState.merging(change.loop, deleted: change.deleted, into: merged)
            }
            if loops != merged { loops = merged }
            return true
        case .unsupported:
            guard loopsOrder.accept(orderToken) else { return true }
            loopsUnsupported = true
            loops = []
            return true
        case .failed:
            loopsOrder.fail(orderToken)
            if !loopsLoaded { loopsLoadFailed = true }
            return false
        }
    }

    /// Records a loop changed by an event or by this app's own request for a list fetch in
    /// flight, then shows it.
    private func receive(_ loop: ClaudioLoop, deleted: Bool) {
        loopsChangesDuringFetch.record((loop: loop, deleted: deleted))
        loops = loopsState.merging(loop, deleted: deleted, into: loops)
    }

    func loop(slug: String) -> ClaudioLoop? {
        loops.first { $0.slug == slug }
    }

    /// Pull-to-refresh or explicit reload of `GET /api/loops`.
    func reloadLoops() async {
        let server = serverURL
        let orderToken = loopsOrder.begin()
        let changes = loopsChangesDuringFetch.begin()
        let result = await Self.fetchLoops(using: client)
        let missed = loopsChangesDuringFetch.end(changes)
        guard server == serverURL else { return }
        if !applyLoopsFetch(result, orderToken: orderToken, missed: missed) {
            scheduleAppSync()
        }
    }

    func loadLoopDetail(slug: String, limit: Int? = nil) async throws -> LoopDetail {
        let server = serverURL
        let updates = loopUpdates[slug]
        let detail = try await client.loop(slug: slug, limit: limit)
        // A change during the fetch may be newer than the answer.
        if server == serverURL, updates == loopUpdates[slug] {
            receive(detail.loop, deleted: detail.loop.isDeleted)
        }
        return detail
    }

    @discardableResult
    func createLoop(_ request: CreateLoopRequest) async throws -> ClaudioLoop {
        let server = serverURL
        let created = try await client.createLoop(request)
        if server == serverURL { receive(created, deleted: false) }
        return created
    }

    @discardableResult
    func updateLoop(slug: String, _ request: UpdateLoopRequest) async throws -> ClaudioLoop {
        let server = serverURL
        let updated = try await client.updateLoop(slug: slug, request)
        if server == serverURL {
            receive(updated, deleted: false)
            loopUpdates[slug, default: 0] += 1
        }
        return updated
    }

    func toggleLoopEnabled(_ loop: ClaudioLoop, enabled: Bool) async throws {
        try await updateLoop(slug: loop.slug, UpdateLoopRequest(enabled: enabled))
    }

    func deleteLoop(slug: String) async throws {
        let server = serverURL
        // Taken before the request: afterwards a new loop may have the slug.
        let existing = loop(slug: slug)
        do {
            try await client.deleteLoop(slug: slug)
        } catch let error as APIError where error.statusCode == 404 {
            // Already deleted on another device.
        }
        if server == serverURL, let existing { receive(existing, deleted: true) }
    }

    func runLoopNow(slug: String, request: RunLoopRequest = RunLoopRequest()) async throws -> RunLoopResult {
        let server = serverURL
        let result = try await client.runLoop(slug: slug, request)
        if server == serverURL {
            loopUpdates[slug, default: 0] += 1
            scheduleAppSync()
        }
        return result
    }

    func createLoopTaskAnyway(slug: String, skippedID: Int64) async throws -> AddLoopTaskResponse {
        let server = serverURL
        let response = try await client.createLoopTaskAnyway(slug: slug, id: skippedID)
        if server == serverURL {
            loopUpdates[slug, default: 0] += 1
            scheduleAppSync()
        }
        return response
    }

    func loadGraph(app: String) async throws {
        let fetch = beginGraphFetch(app)
        DevLog.event("loadGraph.start", ["app": app, "gen": String(fetch), "graph": DevLog.graphState(self, app: app)])
        let server = serverURL
        let graph: AppGraph
        do {
            graph = try await client.appGraph(app: app)
        } catch {
            DevLog.event("loadGraph.error", [
                "app": app, "gen": String(fetch), "error": String(describing: error),
                "cancelled": String(Task.isCancelled),
            ])
            retryUnlessCancelled(error)
            throw error
        }
        let current = server == serverURL && setGraph(graph, for: app, fetch: fetch)
        DevLog.event("loadGraph.result", [
            "app": app, "gen": String(fetch), "nodes": String(graph.nodes.count),
            "current": String(current), "cancelled": String(Task.isCancelled),
        ])
    }

    /// Loads an app's graph for a screen outside the graph (task details in the Inbox or
    /// Completed list).
    func loadGraphInBackground(app: String) async {
        let fetch = beginGraphFetch(app)
        let server = serverURL
        do {
            let graph = try await client.appGraph(app: app)
            if server == serverURL { setGraph(graph, for: app, fetch: fetch) }
        } catch {
            retryUnlessCancelled(error)
        }
    }

    private func retryUnlessCancelled(_ error: Error) {
        guard !Task.isCancelled, !(error is CancellationError), (error as? URLError)?.code != .cancelled else { return }
        scheduleAppSync()
    }

    /// Creates a task from a New Task, Follow-up or Fix problem sheet and remembers its app as
    /// the next New Task's default. The sheets share this so they create tasks the same way.
    func createTaskFromSheet(_ request: CreateTaskRequest) async throws -> ClaudioTask {
        let task = try await client.createTask(request)
        await refreshApp(request.app)
        rememberNewTaskApp(request.app)
        return task
    }

    /// Queues a New Task or Follow-up send in the background so the sheet can close at once.
    /// Persists the stamped request and the images before returning so closing or killing the app
    /// never loses them. Throws, queueing nothing, when the images can't be written.
    func enqueueNewTask(
        app: String,
        prompt: String,
        userText: String,
        images: [AttachedTaskImage] = [],
        followUpEdge: FollowUpEdge? = nil
    ) throws {
        let id = UUID()
        do {
            try TaskImageFiles.app.keep(images, for: .send(id))
        } catch {
            TaskImageFiles.app.remove(.send(id))
            throw error
        }
        let send = pendingTaskSends.enqueue(
            app: app,
            prompt: prompt,
            userText: userText,
            images: images.map(\.image),
            followUpEdge: followUpEdge,
            id: id
        )
        pendingTaskSends.save(for: serverURL, to: UserDefaults.standard)
        startPendingTaskSend(send, server: serverURL)
    }

    /// Queues a whole-project feedback send in the background so the sheet can close at once.
    /// Persists the `client_key`-stamped request before returning so closing, killing the app,
    /// or hitting a server without the route never loses the user's text.
    func enqueueProjectFeedback(project: ProjectFeedbackTarget, text: String) {
        let send = pendingTaskSends.enqueueProjectFeedback(project: project, text: text)
        pendingTaskSends.save(for: serverURL, to: UserDefaults.standard)
        startPendingTaskSend(send, server: serverURL)
    }

    /// Retries a failed background send using its original `CreateOnce`-stamped request.
    func retryPendingTaskSend(_ id: UUID) {
        guard sendTasks[id] == nil, let send = pendingTaskSends.beginRetry(id: id) else { return }
        pendingTaskSends.save(for: serverURL, to: UserDefaults.standard)
        startPendingTaskSend(send, server: serverURL)
    }

    /// Discards a failed background send after the user dismisses it.
    func dismissFailedTaskSend(_ id: UUID) {
        guard sendTasks[id] == nil else { return }
        pendingTaskSends.remove(id: id)
        pendingTaskSends.save(for: serverURL, to: UserDefaults.standard)
        TaskImageFiles.app.remove(.send(id))
    }

    private func loadPendingTaskSends() {
        pendingTaskSends = PendingTaskSends.load(
            for: serverURL,
            from: UserDefaults.standard,
            activeIDs: Set(sendTasks.keys)
        )
        pendingTaskSends.save(for: serverURL, to: UserDefaults.standard)
    }

    private func startPendingTaskSend(_ send: PendingTaskSend, server: URL) {
        let sendClient = APIClient(baseURL: server)
        sendTasks[send.id] = Task { [weak self] in
            #if os(iOS)
            let bgTask = BackgroundTaskAssertion(name: send.isProjectFeedback ? "ProjectFeedback" : "CreateTask")
            defer { bgTask.end() }
            #endif
            do {
                if let feedback = send.projectFeedback {
                    _ = try await sendClient.submitProjectFeedback(projectID: feedback.projectId, feedback.request)
                    guard let self else { return }
                    self.sendTasks.removeValue(forKey: send.id)
                    self.finishPendingTaskSend(send.id, server: server)
                    if server == self.serverURL {
                        self.scheduleAppSync()
                        if self.queueWatchers > 0 { self.scheduleQueueSync() }
                    }
                } else {
                    let task = try await TaskImageSend.run(
                        send, files: .app,
                        upload: { try await sendClient.uploadTaskImage($0, data: $1) },
                        create: { try await sendClient.createTask($0) }
                    )
                    guard let self else { return }
                    self.sendTasks.removeValue(forKey: send.id)
                    self.finishPendingTaskSend(send.id, server: server)
                    self.rememberNewTaskApp(send.request.app)
                    if server == self.serverURL {
                        await self.refreshApp(send.request.app)
                        if let edge = send.followUpEdge {
                            await self.linkFollowUp(task, edge: edge)
                        }
                    } else if let edge = send.followUpEdge {
                        _ = try? await sendClient.addDependency(
                            taskId: task.id,
                            AddDependencyRequest(depKind: edge.depKind, depId: edge.depId, source: "user", reason: edge.reason)
                        )
                    }
                }
            } catch {
                guard let self else { return }
                self.sendTasks.removeValue(forKey: send.id)
                self.failPendingTaskSend(send.id, server: server, error: error.localizedDescription)
            }
        }
    }

    private func finishPendingTaskSend(_ id: UUID, server: URL) {
        if server == serverURL {
            pendingTaskSends.remove(id: id)
            pendingTaskSends.save(for: server, to: UserDefaults.standard)
        } else {
            var stored = PendingTaskSends.load(for: server, from: UserDefaults.standard, activeIDs: Set(sendTasks.keys))
            stored.remove(id: id)
            stored.save(for: server, to: UserDefaults.standard)
        }
        TaskImageFiles.app.remove(.send(id))
    }

    private func failPendingTaskSend(_ id: UUID, server: URL, error: String) {
        if server == serverURL {
            pendingTaskSends.markFailed(id: id, error: error)
            pendingTaskSends.save(for: server, to: UserDefaults.standard)
        } else {
            var stored = PendingTaskSends.load(for: server, from: UserDefaults.standard, activeIDs: Set(sendTasks.keys))
            stored.markFailed(id: id, error: error)
            stored.save(for: server, to: UserDefaults.standard)
        }
    }

    private static let appFoldersKey = "voiceAppFolders"

    /// The last app folders fetched from the server, cached on this device.
    var cachedAppFolders: [String] {
        UserDefaults.standard.stringArray(forKey: Self.appFoldersKey) ?? []
    }

    /// The last app used for a new task on this device, if any.
    var lastNewTaskApp: String? {
        VoiceAppAutoPick.normalizedApp(UserDefaults.standard.string(forKey: VoiceAppAutoPick.lastAppStorageKey))
    }

    /// Remembers the last app used for a new task on this device.
    func rememberNewTaskApp(_ app: String) {
        guard let normalized = VoiceAppAutoPick.normalizedApp(app) else { return }
        UserDefaults.standard.set(normalized, forKey: VoiceAppAutoPick.lastAppStorageKey)
    }

    /// The app folders, for voice vocabulary and the app list. The last good copy is kept on
    /// the phone, so dictation still gets its hint when the server is out of reach.
    func appFolders() async -> [String] {
        if let apps = try? await client.appFolders(), !apps.isEmpty {
            UserDefaults.standard.set(apps, forKey: Self.appFoldersKey)
            return apps
        }
        return cachedAppFolders
    }

    /// The skills fetched so far, per server and app, for New Task autocomplete.
    private var skillCache = SkillCache()

    /// The skill list New Task needs while `app` is selected on the current server.
    func skillsKey(app: String?) -> SkillCache.Key {
        SkillCache.Key(server: serverURL, app: app)
    }

    /// What is known for `key` without asking the server.
    func cachedSkills(for key: SkillCache.Key) -> [Skill] {
        skillCache.skills(for: key)
    }

    /// Fetches `key`'s skills from `GET /api/skills`. An older server without the route returns
    /// `[]`; a network failure falls back to `cachedSkills(for:)`.
    func skills(for key: SkillCache.Key) async -> [Skill] {
        // The client always talks to the current server.
        guard key.server == serverURL, let list = try? await client.skills(app: key.app) else {
            return cachedSkills(for: key)
        }
        skillCache.store(list, for: key)
        return list
    }

    /// The app a spoken request is about. Any failure is no pick, with the reason.
    func pickApp(text: String) async -> PickAppResult {
        do {
            return try await client.pickApp(text: text)
        } catch {
            return PickAppResult(reason: "app picker failed")
        }
    }

    @discardableResult
    func updateTask(_ id: Int64, app: String, _ update: UpdateTaskRequest) async throws -> ClaudioTask {
        try await change(app) { try await self.client.updateTask(id, update) }
    }

    /// Moves `task`, as it is on screen, to another app. Throws when the server refuses, and when it
    /// is too old to know how and left the task where it was.
    func moveTask(_ task: ClaudioTask, to app: String) async throws {
        guard let request = TaskAppChange.request(moving: task, to: app) else { return }
        let server = serverURL
        let reply = try await change(task.app, app) {
            let moved = try await self.client.updateTask(task.id, request)
            if server == self.serverURL, moved.app != task.app { self.dropFromGraph(moved, of: task.app) }
            return moved
        }
        if TaskAppChange.wasIgnored(moving: task, reply: reply) {
            throw APIError(message: TaskAppChange.unsupportedText)
        }
    }

    /// Takes a moved task out of its old app's graph at once: that graph may not be on screen, or
    /// its refetch may fail. A screen that had the task only from there keeps this copy.
    private func dropFromGraph(_ moved: ClaudioTask, of app: String) {
        if !tasks.contains(where: { $0.id == moved.id }) { loadedTasks[moved.id] = moved }
        graphs[app] = graphs[app]?.removingTask(moved.id)
    }

    /// Fires a trigger on `task` as it is on screen: the server refuses when it changed since.
    @discardableResult
    func fire(_ trigger: String, on task: ClaudioTask, holder: String? = nil) async throws -> ClaudioTask {
        let body = TransitionRequest(expectedRevision: task.revision, holder: holder)
        return try await change(task.app) { try await self.client.fire(task.id, trigger: trigger, body) }
    }

    /// Approves `task` from its details screen, which stays open on it: also when the lists drop its
    /// row, or miss it for a moment.
    func approveFromDetails(_ task: ClaudioTask, holder: String) async throws {
        let server = serverURL
        detailsApproval.begin(taskID: task.id)
        if loadedTasks[task.id] == nil { loadedTasks[task.id] = task }
        // The id means another task on another server.
        defer { if server == serverURL { detailsApproval.end(taskID: task.id) } }
        try await fire(TaskDisplay.approveTrigger, on: task, holder: holder)
    }

    /// Holds or releases a task for one editor, whatever changed on it meanwhile.
    func fireHold(_ trigger: String, _ id: Int64, app: String, holder: String) async throws {
        try await change(app) { try await self.client.fire(id, trigger: trigger, TransitionRequest(holder: holder)) }
    }

    /// Runs a request that changes a task and swaps in the server's copy. A refusal (409) also
    /// swaps in the task the server sent, then rethrows so the screen shows the server's message.
    /// `apps` are the ones it may have changed.
    @discardableResult
    private func change(_ apps: String..., request: () async throws -> ClaudioTask) async throws -> ClaudioTask {
        let server = serverURL
        do {
            let task = try await request()
            if server == serverURL { replaceLocal(task) }
            await refreshApps(apps)
            return task
        } catch let error as APIError {
            if let task = error.task, server == serverURL {
                replaceLocal(task)
                await refreshApps(apps)
            }
            throw error
        }
    }

    /// The Queued list, in running order, with a drag still being saved already in place.
    var queuedTasks: [ClaudioTask] { QueuedTasks.select(from: tasks, order: queuedOrder) }

    /// The drafts the orchestrator has yet to place, in the order it will, likewise.
    var placementQueue: [ClaudioTask] { PlacementQueue.select(from: tasks, order: placementOrder) }

    /// Shows the queued tasks in the order the user dragged them into and saves it.
    func reorderQueue(_ ids: [Int64]) {
        reorder(ids, \.queuedOrder) { try await $0.setTaskOrder($1) }
    }

    /// The same for the drafts waiting to be placed.
    func reorderPlacement(_ ids: [Int64]) {
        reorder(ids, \.placementOrder) { try await $0.setPlacementOrder($1) }
    }

    /// Keeps a dragged order in `pending`, where its list reads it, until `save` is done. One request at
    /// a time: a drag made meanwhile is sent after it, so the last one wins. A failure puts the
    /// list back in the server's order and posts a notice.
    private func reorder(
        _ ids: [Int64],
        _ pending: ReferenceWritableKeyPath<InboxStore, [Int64]?>,
        save: @escaping (APIClient, [Int64]) async throws -> [ClaudioTask]
    ) {
        let isSaving = self[keyPath: pending] != nil
        self[keyPath: pending] = ids
        guard !isSaving else { return }
        let server = serverURL
        let client = client
        Task {
            while server == serverURL, let order = self[keyPath: pending] {
                do {
                    let saved = try await save(client, order)
                    guard server == serverURL else { return }
                    // A list fetched before the save would bring the old order back.
                    _ = nextTasksGen()
                    saved.forEach(replaceLocal)
                    scheduleAppSync()
                    if self[keyPath: pending] == order { self[keyPath: pending] = nil }
                } catch {
                    guard server == serverURL else { return }
                    self[keyPath: pending] = nil
                    notice = "Couldn't change the order: \(error.localizedDescription)"
                }
            }
        }
    }

    /// Swaps in the server's copy of a task already in the task list, so the screen shows the
    /// new status before the next sync.
    private func replaceLocal(_ task: ClaudioTask) {
        if loadedTasks[task.id] != nil { loadedTasks[task.id] = task }
        guard let index = tasks.firstIndex(where: { $0.id == task.id }) else { return }
        tasks[index] = task
    }

    /// Deletes `task` as it is on screen; refused when it changed since (it started, say).
    func deleteTask(_ task: ClaudioTask) async throws {
        do {
            try await client.deleteTask(task.id, expectedRevision: task.revision)
        } catch let error as APIError {
            if let current = error.task { replaceLocal(current) }
            await refreshApp(task.app)
            throw error
        }
        await refreshApp(task.app)
    }

    func addDependency(taskId: Int64, app: String, depKind: String, depId: Int64, reason: String? = nil) async throws {
        _ = try await client.addDependency(taskId: taskId, AddDependencyRequest(depKind: depKind, depId: depId, source: "user", reason: reason))
        await refreshApp(app)
    }

    /// Adds the edge from `original` to the follow-up `created`, whatever the original's status,
    /// so the graph connects them (a done original is already satisfied, so nothing waits). A
    /// failed edge keeps the created task and only posts a notice.
    func linkFollowUp(_ created: ClaudioTask, to original: ClaudioTask) async {
        guard let edge = FollowUpContext.dependencyEdge(for: original) else { return }
        await linkFollowUp(created, edge: edge)
    }

    private func linkFollowUp(_ created: ClaudioTask, edge: FollowUpEdge) async {
        do {
            try await addDependency(taskId: created.id, app: created.app, depKind: edge.depKind,
                                    depId: edge.depId, reason: edge.reason)
        } catch {
            notice = FollowUpContext.edgeFailedNotice(originalID: edge.depId)
        }
    }

    /// Makes `taskId` wait on what dependency `id` waits on, instead of the task that did.
    func repointDependency(_ id: Int64, to taskId: Int64, app: String) async throws {
        _ = try await client.repointDependency(id, RepointDependencyRequest(taskId: taskId))
        await refreshApp(app)
    }

    func deleteDependency(_ id: Int64, app: String) async throws {
        try await client.deleteDependency(id)
        await refreshApp(app)
    }

    /// Approves the project's drafts that were on screen.
    func approveProject(_ id: Int64, app: String, taskIDs: [Int64]) async throws {
        try await client.approveProject(id, taskIDs: taskIDs)
        await refreshApp(app)
    }

    /// Fetches the orchestrator queue. Errors go to queueError, not lastError: a server without
    /// the queue routes must not break the rest of the app.
    /// False when it failed in a way worth retrying (not on a server without the route).
    @discardableResult
    func loadOrchestrateQueue() async -> Bool {
        let fetch = queueOrder.begin()
        latestQueueFetch = fetch
        do {
            let queue = try await client.orchestrateJobs()
            guard queueOrder.accept(fetch) else { return true }
            orchestrateQueue = queue
            queueError = nil
            return true
        } catch is CancellationError {
            return true
        } catch let urlError as URLError where urlError.code == .cancelled {
            return true
        } catch {
            if fetch == latestQueueFetch { queueError = error.localizedDescription }
            guard let status = (error as? APIError)?.statusCode else { return false }
            return ModelSettingsEdit.isMissingEndpoint(statusCode: status)
        }
    }

    /// Settings' Models section: nil when the server has no model settings endpoint.
    @discardableResult
    func modelSettings() async throws -> ModelSettings? {
        try await fetchSetting(\.savedModelSettings) { try await $0.modelSettings() }
    }

    /// Settings' Models section: nil when the server has no available-models endpoint.
    @discardableResult
    func availableModels() async throws -> AvailableModels? {
        try await fetchSetting(\.savedAvailableModels) { try await $0.availableModels() }
    }

    func updateModelSettings(_ update: ModelSettingsUpdate) async throws -> ModelSettings {
        try await saveSetting(\.savedModelSettings) { try await $0.updateModelSettings(update) }
    }

    /// Settings' Agents section: nil when the server has no agent settings endpoint.
    @discardableResult
    func agentSettings() async throws -> AgentSettings? {
        try await fetchSetting(\.savedAgentSettings) { try await $0.agentSettings() }
    }

    func updateAgentSettings(_ update: AgentSettingsUpdate) async throws -> AgentSettings {
        try await saveSetting(\.savedAgentSettings) { try await $0.updateAgentSettings(update) }
    }

    /// Settings' Explainer Profile section: nil when the server has no explainer endpoint. Not a
    /// SavedSetting, because no event carries the profile.
    func explainerSettings() async throws -> ExplainerSettings? {
        try await client.explainerSettings()
    }

    func updateExplainerSettings(_ settings: ExplainerSettings) async throws -> ExplainerSettings {
        try await client.updateExplainerSettings(settings)
    }

    private func fetchSetting<Value>(
        _ setting: ReferenceWritableKeyPath<InboxStore, SavedSetting<Value>>,
        _ request: (APIClient) async throws -> Value?
    ) async throws -> Value? {
        let server = serverURL
        let fetch = self[keyPath: setting].beginFetch()
        let value = try await request(client)
        if let value, server == serverURL { self[keyPath: setting].fetched(value, fetch: fetch) }
        return value
    }

    private func saveSetting<Value>(
        _ setting: ReferenceWritableKeyPath<InboxStore, SavedSetting<Value>>,
        _ request: (APIClient) async throws -> Value
    ) async throws -> Value {
        let server = serverURL
        let events = self[keyPath: setting].events
        let value = try await request(client)
        if server == serverURL { self[keyPath: setting].saved(value, eventsAtStart: events) }
        return value
    }

    /// The Statistics screen's calls. They return nil when the server has no statistics routes.
    func stats(_ filters: StatsFilters, groupBy: StatsGroupBy?, now: Date = Date()) async throws -> StatsResponse? {
        try await client.stats(filters, groupBy: groupBy, now: now)
    }

    func statsTop(_ filters: StatsFilters, metric: StatsTopMetric, limit: Int, now: Date = Date()) async throws -> [TopTask]? {
        try await client.statsTop(filters, metric: metric, limit: limit, now: now)
    }

    func statsTasks(_ filters: StatsFilters, search: String?, limit: Int, offset: Int,
                    allStatuses: Bool = false, now: Date = Date()) async throws -> StatsTasksPage? {
        try await client.statsTasks(filters, search: search, limit: limit, offset: offset, allStatuses: allStatuses, now: now)
    }

    func statsLoops(_ filters: StatsFilters, now: Date = Date()) async throws -> StatsLoopsResponse? {
        try await client.statsLoops(filters, now: now)
    }

    func statsLoopRuns(_ loopID: Int64, filters: StatsFilters, limit: Int, offset: Int,
                       now: Date = Date()) async throws -> StatsLoopRunsPage? {
        try await client.statsLoopRuns(loopID, filters: filters, limit: limit, offset: offset, now: now)
    }

    /// What agents notified about one task.
    func taskNotifications(_ id: Int64) async throws -> [TaskNotification] {
        try await client.taskNotifications(id)
    }

    /// The checks one task's agent ran.
    func taskChecks(_ id: Int64) async throws -> [TaskCheck] {
        try await client.taskChecks(id)
    }

    /// The per-task run page.
    func taskRuns(_ id: Int64) async throws -> [TaskRun] {
        try await client.taskRuns(id)
    }

    /// The projects of an app, for the Statistics project chip.
    func statsProjects(app: String) async throws -> [Project] {
        try await client.projects(app: app)
    }

    func retryOrchestrateJob(_ id: Int64) async throws {
        _ = try await client.retryOrchestrateJob(id)
        await loadOrchestrateQueue()
    }

    private func scheduleQueueSync() {
        queueSyncTask?.cancel()
        queueSyncTask = Task { [weak self] in
            // Coalesce bursts (a pass that adds many tasks) into one fetch.
            try? await Task.sleep(for: .milliseconds(100))
            var failures = 0
            while let self, !Task.isCancelled, self.queueWatchers > 0 {
                if await self.loadOrchestrateQueue() { return }
                failures += 1
                try? await Task.sleep(for: RetryDelay.after(failures: failures))
            }
        }
    }

    private func scheduleAppSync() {
        appSyncTask?.cancel()
        appSyncTask = Task { [weak self] in
            // Coalesce rapid event bursts into a single parallel refresh.
            try? await Task.sleep(for: .milliseconds(100))
            var failures = 0
            while let self, !Task.isCancelled {
                if await self.syncApps() { return }
                failures += 1
                try? await Task.sleep(for: RetryDelay.after(failures: failures))
            }
        }
    }

    /// Fetches the app counts, the tasks, the graphs on screen and, after a failure, the reviews;
    /// false when one of them failed.
    private func syncApps() async -> Bool {
        let c = client
        let server = serverURL
        let shown = watchedApps.keys
        let listGen = nextAppsGen()
        let tGen = nextTasksGen()
        let probeProjects = !projectsUnsupported
        let pGen: UInt64? = probeProjects ? nextProjectsGen() : nil
        let retry = reviewsOrder.needsRetry
            ? (reviews: reviewsOrder.begin(), changes: changesDuringFetch.begin()) : nil
        let retryLoops = loopsOrder.needsRetry
            ? (order: loopsOrder.begin(), changes: loopsChangesDuringFetch.begin()) : nil
        async let refreshedLoops: LoopsFetch? = retryLoops == nil ? nil : Self.fetchLoops(using: c)
        async let refreshedReviews: [Review]? = retry == nil ? nil : try? c.reviews()
        async let refreshedApps: [AppSummary]? = try? c.apps()
        async let refreshedTasks: [ClaudioTask]? = try? c.tasks()
        async let refreshedProjects: ProjectsFetch? = probeProjects ? Self.fetchAllProjects(using: c) : nil
        async let graphsFetched = fetchGraphs(shown)
        let (list, taskList, gotGraphs) = await (refreshedApps, refreshedTasks, graphsFetched)
        let projectsResult = await refreshedProjects
        let reviewList = await refreshedReviews
        let missed = retry.map { changesDuringFetch.end($0.changes) } ?? []
        let loopsResult = await refreshedLoops
        let missedLoops = retryLoops.map { loopsChangesDuringFetch.end($0.changes) } ?? []
        guard !Task.isCancelled, server == serverURL else { return true }
        if let retry {
            if let reviewList {
                if reviewsOrder.accept(retry.reviews) {
                    let known = knownCards, newReviews = reviewsLoaded
                    reviewsLoaded = true
                    reviews = reviewList
                    for change in missed where change.isReview { apply(change) }
                    notifyMissed(reviews: newReviews ? reviews : [], known: known)
                    syncBadge()
                }
            } else {
                reviewsOrder.fail(retry.reviews)
            }
        }
        if let list {
            setApps(list, generation: listGen)
        }
        if let taskList {
            setTasks(taskList, generation: tGen)
        }
        let gotProjects: Bool
        if let pGen, let projectsResult {
            gotProjects = applyProjectsFetch(projectsResult, generation: pGen)
        } else {
            gotProjects = true
        }
        let gotLoops: Bool
        if let retryLoops, let loopsResult {
            gotLoops = applyLoopsFetch(loopsResult, orderToken: retryLoops.order, missed: missedLoops)
        } else {
            gotLoops = !loopsOrder.needsRetry
        }
        return list != nil && taskList != nil && gotProjects && gotGraphs && !reviewsOrder.needsRetry && gotLoops
    }

    /// The cards the app has, by what a notification about them would open.
    private var knownCards: Set<PushRoute> {
        Set((open + answered).map { .question($0.id) } + reviews.map { .review($0.id) })
    }

    /// The Mac's notifications for cards a fetch brought that were not `known`.
    private func notifyMissed(questions: [Question] = [], reviews: [Review] = [], known: Set<PushRoute>) {
        #if os(macOS)
        MacNotifier.shared.postMissed(questions: questions, reviews: reviews, known: known)
        #endif
    }

    /// Fetches the graphs of `apps` at once; false when one failed.
    private func fetchGraphs(_ apps: [String]) async -> Bool {
        let c = client
        let server = serverURL
        let fetches = apps.map { ($0, beginGraphFetch($0)) }
        return await withTaskGroup(of: (String, Int, AppGraph?).self) { group in
            for (app, fetch) in fetches {
                group.addTask { (app, fetch, try? await c.appGraph(app: app)) }
            }
            var all = true
            for await (app, fetch, graph) in group {
                guard let graph else { all = false; continue }
                if server == serverURL { setGraph(graph, for: app, fetch: fetch) }
            }
            return all
        }
    }

    /// The app counts, tasks, its graph and those on screen right after this device changed
    /// something in the app. The change is saved whatever happens here, so a failure is retried in the
    /// background.
    private func refreshApp(_ app: String) async { await refreshApps([app]) }

    private func refreshApps(_ changed: [String]) async {
        appSyncTask?.cancel()
        let c = client
        let server = serverURL
        let listGen = nextAppsGen()
        let tGen = nextTasksGen()
        let probeProjects = !projectsUnsupported
        let pGen: UInt64? = probeProjects ? nextProjectsGen() : nil
        // The cancelled sync may have been about another graph on screen, so fetch them all.
        let shown = Set(watchedApps.keys).union(changed).sorted()
        async let fetchedApps: [AppSummary]? = try? c.apps()
        async let graphsFetched = fetchGraphs(shown)
        async let fetchedTasks: [ClaudioTask]? = try? c.tasks()
        async let fetchedProjects: ProjectsFetch? = probeProjects ? Self.fetchAllProjects(using: c) : nil
        let (list, gotGraphs, taskList) = await (fetchedApps, graphsFetched, fetchedTasks)
        let projectsResult = await fetchedProjects
        guard server == serverURL else { return }
        if let list { setApps(list, generation: listGen) }
        if let taskList { setTasks(taskList, generation: tGen) }
        let gotProjects: Bool
        if let pGen, let projectsResult {
            gotProjects = applyProjectsFetch(projectsResult, generation: pGen)
        } else {
            gotProjects = true
        }
        if list == nil || !gotGraphs || taskList == nil || !gotProjects || reviewsOrder.needsRetry
            || loopsOrder.needsRetry { scheduleAppSync() }
    }

    private func setApps(_ list: [AppSummary], generation: UInt64) {
        guard generation == appsGen else { return }
        let sorted = AppOrdering.sort(list, reviews: reviews, tasks: tasks)
        if sorted != apps { apps = sorted }
    }

    private func sortApps() {
        let sorted = AppOrdering.sort(apps, reviews: reviews, tasks: tasks)
        if sorted != apps { apps = sorted }
    }

    /// Shows a fetched graph unless a newer fetch's graph is on screen already.
    @discardableResult
    private func setGraph(_ graph: AppGraph, for app: String, fetch: Int) -> Bool {
        guard graphOrder[app, default: FetchOrder()].accept(fetch) else {
            DevLog.event("store.setGraph.stale", [
                "app": app, "gen": String(fetch), "nodes": String(graph.nodes.count),
            ])
            return false
        }
        graphs[app] = graph
        setProjectTitles(graph.projects)
        return true
    }

    private func setTasks(_ list: [ClaudioTask], generation: UInt64) {
        guard generation == tasksGen else { return }
        tasks = list
        if projectsUnsupported {
            setProjectsIfChanged(ProjectCardBuilder.fallbackProjects(from: list, titles: projectTitles))
        }
        completed = CompletedPaging.apply(allTasks: list, to: completed)
        loadMissingProjectTitles()
    }

    private func setProjectsIfChanged(_ list: [Project]) {
        if projects != list { projects = list }
    }

    private enum ProjectsFetch: Sendable {
        case loaded([Project])
        case unsupported
        case failed
    }

    nonisolated private static func fetchAllProjects(using c: APIClient) async -> ProjectsFetch {
        do {
            if let list = try await c.allProjects() {
                return .loaded(list)
            }
            return .unsupported
        } catch {
            return .failed
        }
    }

    @discardableResult
    private func applyProjectsFetch(_ result: ProjectsFetch, generation: UInt64) -> Bool {
        guard generation == projectsGen else { return true }
        switch result {
        case .loaded(let list):
            projectsUnsupported = false
            setProjectsIfChanged(list)
            setProjectTitles(list)
            return true
        case .unsupported:
            projectsUnsupported = true
            setProjectsIfChanged(ProjectCardBuilder.fallbackProjects(from: tasks, titles: projectTitles))
            return true
        case .failed:
            return false
        }
    }

    private func nextProjectsGen() -> UInt64 {
        projectsGen &+= 1
        return projectsGen
    }

    private func nextTasksGen() -> UInt64 {
        tasksGen &+= 1
        return tasksGen
    }

    private func nextAppsGen() -> UInt64 {
        appsGen &+= 1
        return appsGen
    }

    private func nextBellGen() -> UInt64 {
        bellGen &+= 1
        return bellGen
    }

    private enum BellFetch: Sendable {
        case loaded(BellNotificationPage)
        case unsupported
        case failed
    }

    nonisolated private static func fetchBellPage(using c: APIClient, limit: Int) async -> BellFetch {
        do {
            if let page = try await c.bellNotificationsPage(limit: limit) {
                return .loaded(page)
            }
            return .unsupported
        } catch {
            return .failed
        }
    }

    private func applyBellRefresh(_ result: BellFetch, loaded: Bool, generation: UInt64) {
        guard generation == bellGen else { return }
        switch result {
        case .loaded(let page):
            if loaded {
                bell = BellPaging.apply(page: page, to: bell, replacing: true)
            } else {
                bell = BellPaging.applyProbe(page: page, to: bell)
            }
        case .unsupported:
            bell = BellPaging.applyUnsupported(to: bell)
        case .failed:
            break
        }
    }

    /// Loads the first page of bell notifications unless already loaded.
    func loadBellNotificationsIfNeeded() async {
        guard !bell.loaded, !bell.isLoading else { return }
        await reloadBellNotifications()
    }

    /// Loads page 1 of bell notifications, replacing the loaded list.
    func reloadBellNotifications() async {
        let gen = nextBellGen()
        await loadBellPage(before: nil, generation: gen)
    }

    /// A bell row appeared: near the end of the list, load the next page.
    func bellNotificationAppeared(_ id: Int64) {
        guard BellPaging.shouldLoadMore(appeared: id, feed: bell) else { return }
        Task { await loadMoreBellNotifications() }
    }

    /// Retries the failed bell page (or page 1 if none loaded yet).
    func retryBellNotifications() async {
        bell.error = nil
        if bell.loaded {
            await loadMoreBellNotifications()
        } else {
            await reloadBellNotifications()
        }
    }

    private func loadMoreBellNotifications() async {
        guard bell.loaded, bell.hasMore, !bell.isLoading, let cursor = bell.cursor else { return }
        await loadBellPage(before: cursor, generation: bellGen)
    }

    private func loadBellPage(before: String?, generation: UInt64) async {
        let server = serverURL
        bell.isLoading = true
        do {
            let page = try await client.bellNotificationsPage(limit: BellPaging.pageSize, before: before)
            guard generation == bellGen, server == serverURL else { return }
            if let page {
                bell = BellPaging.apply(page: page, to: bell, replacing: before == nil)
            } else {
                bell = BellPaging.applyUnsupported(to: bell)
            }
        } catch {
            guard generation == bellGen, server == serverURL else { return }
            bell.isLoading = false
            if !(error is CancellationError), (error as? URLError)?.code != .cancelled {
                bell.error = error.localizedDescription
            }
        }
    }

    /// Marks one bell notification read. Returns true when handled (200 or 404), false on a
    /// transient failure so a pending push-tap read can be retried after reconnecting.
    @discardableResult
    func markBellNotificationRead(_ id: Int64) async -> Bool {
        let server = serverURL
        do {
            let response = try await client.markBellNotificationRead(id)
            guard server == serverURL else { return true }
            if let response {
                bell = BellPaging.apply(readResponse: response, to: bell)
            }
            return true
        } catch {
            return false
        }
    }

    /// Marks every unread bell notification read.
    func markAllBellNotificationsRead() async {
        let server = serverURL
        do {
            guard let response = try await client.markAllBellNotificationsRead(), server == serverURL else { return }
            bell = BellPaging.apply(readAllResponse: response, to: bell)
        } catch {
            notice = "Couldn't mark notifications read: \(error.localizedDescription)"
        }
    }

    private func beginGraphFetch(_ app: String) -> Int {
        graphOrder[app, default: FetchOrder()].begin()
    }

    private func syncBadge() {
        #if canImport(UIKit)
        PushManager.shared.syncBadge(badgeCount)
        #elseif os(macOS)
        MacNotifier.shared.syncBadge(badgeCount)
        #endif
    }

    /// Puts a card in the right list.
    private func remove(questionID id: Int64) {
        open.removeAll { $0.id == id }
        answered.removeAll { $0.id == id }
        syncBadge()
    }

    private func show(_ q: Question) {
        deletedQuestions.remove(q.id)
        open.removeAll { $0.id == q.id }
        answered.removeAll { $0.id == q.id }
        if q.isOpen {
            open.append(q)
            open.sort { $0.id < $1.id }
        } else {
            answered.insert(q, at: 0)
            answered.sort { ($0.answeredAt ?? .distantPast) > ($1.answeredAt ?? .distantPast) }
        }
        syncBadge()
    }
}

#if os(iOS)
/// Keeps an in-flight create request alive briefly if the user leaves the app right after Send.
@MainActor
private final class BackgroundTaskAssertion {
    private var identifier: UIBackgroundTaskIdentifier = .invalid

    init(name: String) {
        identifier = UIApplication.shared.beginBackgroundTask(withName: name) { [weak self] in
            MainActor.assumeIsolated {
                self?.end()
            }
        }
    }

    func end() {
        guard identifier != .invalid else { return }
        let id = identifier
        identifier = .invalid
        UIApplication.shared.endBackgroundTask(id)
    }
}
#endif
