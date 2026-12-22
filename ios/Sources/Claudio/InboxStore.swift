import Foundation
import ClaudioCore
import Observation

/// Claudio's state: open and answered cards, kept in sync over the WebSocket.
/// Everything is refetched on every (re)connect, so a missed event heals itself.
@MainActor @Observable
final class InboxStore {
    var open: [Question] = []
    var answered: [Question] = []
    var apps: [AppSummary] = []
    /// Every non-cancelled task, so the Inbox can show the task of each open question.
    var tasks: [ClaudioTask] = []
    var graphs: [String: AppGraph] = [:]
    var activeApp: String?
    /// A task node to bring into view (one just created); GraphView for its app takes it.
    var graphFocus: GraphFocusTarget?
    /// The orchestrator queue, loaded by OrchestratorQueueView; nil until its first load.
    var orchestrateQueue: OrchestrateQueue?
    var queueError: String?
    /// True while OrchestratorQueueView is on screen. Events refetch the queue only then.
    var queueVisible = false
    var connected = false
    var lastError: String?
    var serverURL: URL

    @ObservationIgnored private var appSyncTask: Task<Void, Never>?
    @ObservationIgnored private var appsGen: UInt64 = 0
    @ObservationIgnored private var tasksGen: UInt64 = 0
    @ObservationIgnored private var graphGen: [String: UInt64] = [:]
    @ObservationIgnored private var queueSyncTask: Task<Void, Never>?
    @ObservationIgnored private var queueGen: UInt64 = 0

    init(serverURL: URL) {
        self.serverURL = serverURL
    }

    private var client: APIClient { APIClient(baseURL: serverURL) }

    /// The Next segment: tasks with open questions, questions with no task, then draft tasks.
    var inboxSections: InboxSections {
        InboxSections.group(open: open, tasks: tasks)
    }

    /// Done tasks completed in the last 7 days, newest first, capped at 10.
    var recentlyCompletedTasks: [ClaudioTask] {
        RecentlyCompletedTasks.select(from: tasks)
    }

    /// Runs until the task is cancelled: fetch everything, follow events, reconnect after 2 s.
    func run() async {
        defer {
            appSyncTask?.cancel()
            queueSyncTask?.cancel()
        }
        while !Task.isCancelled {
            do {
                try await refresh()
                connected = true
                for try await event in client.events() {
                    apply(event)
                }
            } catch {
                lastError = error.localizedDescription
            }
            connected = false
            try? await Task.sleep(for: .seconds(2))
        }
    }

    func refresh() async throws {
        appSyncTask?.cancel()
        let listGen = nextAppsGen()
        async let o = client.questions(status: "open")
        async let a = client.questions(status: "answered")
        async let fetchedApps = client.apps()
        let tGen = nextTasksGen()
        // Optional: a failed tasks fetch only costs the task titles, never the questions.
        async let fetchedTasks: [ClaudioTask]? = try? client.tasks()
        let (openList, answeredList, appList) = try await (o, a, fetchedApps)
        open = openList
        answered = answeredList
        setApps(appList, generation: listGen)
        if let taskList = await fetchedTasks {
            setTasks(taskList, generation: tGen)
        }
        if let app = activeApp {
            let gGen = nextGraphGen(for: app)
            if let g = try? await client.appGraph(app: app) {
                setGraph(g, for: app, generation: gGen)
            }
        }
        if queueVisible {
            scheduleQueueSync()
        }
        lastError = nil
        #if canImport(UIKit)
        PushManager.shared.syncBadge(open.count)
        #endif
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
        let result = try await client.answer(question.id, draft.answer(for: question))
        switch result {
        case .saved(let q), .alreadyAnswered(let q): apply(q)
        }
        return result
    }

    /// Deletes an answered question, drops its card, and refreshes the lists.
    func deleteQuestion(_ q: Question) async throws {
        try await client.deleteQuestion(q.id)
        remove(questionID: q.id)
        scheduleAppSync()
        try? await refresh()
    }

    func apply(_ event: ServerEvent) {
        if QuestionDeletion.isDeletion(event), let q = event.question {
            remove(questionID: q.id)
        } else if let q = event.question {
            apply(q)
        }
        // Any task, dependency, or question event may affect app counts and the open graph.
        if event.task != nil || event.dependency != nil || event.question != nil {
            scheduleAppSync()
        }
        // orchestrate.* events change the queue; a new task can join a queued job.
        if queueVisible, event.orchestrateJob != nil || event.task != nil {
            scheduleQueueSync()
        }
    }

    func loadGraph(app: String) async throws {
        activeApp = app
        let gGen = nextGraphGen(for: app)
        let graph = try await client.appGraph(app: app)
        setGraph(graph, for: app, generation: gGen)
    }

    func createTask(app: String, title: String?, prompt: String) async throws -> ClaudioTask {
        let t = try await client.createTask(CreateTaskRequest(app: app, title: title, prompt: prompt))
        try? await refreshApp(app)
        return t
    }

    private static let appFoldersKey = "voiceAppFolders"

    /// The app folders, for voice vocabulary and the app list. The last good copy is kept on
    /// the phone, so dictation still gets its hint when the server is out of reach.
    func appFolders() async -> [String] {
        if let apps = try? await client.appFolders(), !apps.isEmpty {
            UserDefaults.standard.set(apps, forKey: Self.appFoldersKey)
            return apps
        }
        return UserDefaults.standard.stringArray(forKey: Self.appFoldersKey) ?? []
    }

    /// The app a spoken request is about. Any failure is no pick, with the reason.
    func pickApp(text: String) async -> PickAppResult {
        do {
            return try await client.pickApp(text: text)
        } catch {
            return PickAppResult(reason: "app picker failed")
        }
    }

    func updateTask(_ id: Int64, app: String, title: String? = nil, prompt: String? = nil, status: String? = nil) async throws {
        _ = try await client.updateTask(id, UpdateTaskRequest(title: title, prompt: prompt, status: status))
        try? await refreshApp(app)
    }

    func deleteTask(_ id: Int64, app: String) async throws {
        try await client.deleteTask(id)
        try? await refreshApp(app)
    }

    func completeTask(_ id: Int64, app: String, summary: String? = nil) async throws {
        _ = try await client.completeTask(id, summary: summary)
        try? await refreshApp(app)
    }

    func addDependency(taskId: Int64, app: String, depKind: String, depId: Int64, reason: String? = nil) async throws {
        _ = try await client.addDependency(taskId: taskId, AddDependencyRequest(depKind: depKind, depId: depId, source: "user", reason: reason))
        try? await refreshApp(app)
    }

    func deleteDependency(_ id: Int64, app: String) async throws {
        try await client.deleteDependency(id)
        try? await refreshApp(app)
    }

    func approveProject(_ id: Int64, app: String) async throws {
        try await client.approveProject(id)
        try? await refreshApp(app)
    }

    /// Fetches the orchestrator queue. Errors go to queueError, not lastError: a server without
    /// the queue routes must not break the rest of the app.
    func loadOrchestrateQueue() async {
        let gen = nextQueueGen()
        do {
            let queue = try await client.orchestrateJobs()
            guard gen == queueGen else { return }
            orchestrateQueue = queue
            queueError = nil
        } catch is CancellationError {
            return
        } catch let urlError as URLError where urlError.code == .cancelled {
            return
        } catch {
            guard gen == queueGen else { return }
            queueError = error.localizedDescription
        }
    }

    /// Settings' Models section: nil when the server has no model settings endpoint.
    func modelSettings() async throws -> ModelSettings? {
        try await client.modelSettings()
    }

    /// Settings' Models section: nil when the server has no available-models endpoint.
    func availableModels() async throws -> AvailableModels? {
        try await client.availableModels()
    }

    func updateModelSettings(_ update: ModelSettingsUpdate) async throws -> ModelSettings {
        try await client.updateModelSettings(update)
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
            guard let self, !Task.isCancelled, self.queueVisible else { return }
            await self.loadOrchestrateQueue()
        }
    }

    private func nextQueueGen() -> UInt64 {
        queueGen &+= 1
        return queueGen
    }

    private func scheduleAppSync() {
        appSyncTask?.cancel()
        appSyncTask = Task { [weak self] in
            // Coalesce rapid event bursts into a single parallel refresh.
            try? await Task.sleep(for: .milliseconds(100))
            guard let self, !Task.isCancelled else { return }
            let c = self.client
            let app = self.activeApp
            let listGen = self.nextAppsGen()
            let tGen = self.nextTasksGen()
            let gGen = app.map { self.nextGraphGen(for: $0) }
            async let refreshedApps: [AppSummary]? = try? c.apps()
            async let refreshedTasks: [ClaudioTask]? = try? c.tasks()
            async let refreshedGraph: AppGraph? = {
                guard let app else { return nil }
                return try? await c.appGraph(app: app)
            }()
            let (list, taskList, graph) = await (refreshedApps, refreshedTasks, refreshedGraph)
            guard !Task.isCancelled else { return }
            if let list {
                self.setApps(list, generation: listGen)
            }
            if let taskList {
                self.setTasks(taskList, generation: tGen)
            }
            if let app, let graph, let gGen {
                self.setGraph(graph, for: app, generation: gGen)
            }
        }
    }

    private func refreshApp(_ app: String) async throws {
        appSyncTask?.cancel()
        let listGen = nextAppsGen()
        let gGen = nextGraphGen(for: app)
        let tGen = nextTasksGen()
        async let fetchedApps = client.apps()
        async let g = client.appGraph(app: app)
        async let fetchedTasks: [ClaudioTask]? = try? client.tasks()
        let (list, graph) = try await (fetchedApps, g)
        setApps(list, generation: listGen)
        setGraph(graph, for: app, generation: gGen)
        if let taskList = await fetchedTasks {
            setTasks(taskList, generation: tGen)
        }
    }

    private func setApps(_ list: [AppSummary], generation: UInt64) {
        guard generation == appsGen else { return }
        apps = list.sorted { $0.app.localizedCaseInsensitiveCompare($1.app) == .orderedAscending }
    }

    private func setGraph(_ graph: AppGraph, for app: String, generation: UInt64) {
        guard generation == graphGen[app] else { return }
        graphs[app] = graph
    }

    private func setTasks(_ list: [ClaudioTask], generation: UInt64) {
        guard generation == tasksGen else { return }
        tasks = list
    }

    private func nextTasksGen() -> UInt64 {
        tasksGen &+= 1
        return tasksGen
    }

    private func nextAppsGen() -> UInt64 {
        appsGen &+= 1
        return appsGen
    }

    private func nextGraphGen(for app: String) -> UInt64 {
        let next = (graphGen[app] ?? 0) &+ 1
        graphGen[app] = next
        return next
    }

    /// Puts a card in the right list.
    private func remove(questionID id: Int64) {
        open.removeAll { $0.id == id }
        answered.removeAll { $0.id == id }
        #if canImport(UIKit)
        PushManager.shared.syncBadge(open.count)
        #endif
    }

    func apply(_ q: Question) {
        open.removeAll { $0.id == q.id }
        answered.removeAll { $0.id == q.id }
        if q.isOpen {
            open.append(q)
            open.sort { $0.id < $1.id }
        } else {
            answered.insert(q, at: 0)
            answered.sort { ($0.answeredAt ?? .distantPast) > ($1.answeredAt ?? .distantPast) }
        }
        #if canImport(UIKit)
        PushManager.shared.syncBadge(open.count)
        #endif
    }
}
