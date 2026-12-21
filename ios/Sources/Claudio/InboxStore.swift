import Foundation
import ClaudioCore
import Observation

/// The app's state: open and answered cards, kept in sync over the WebSocket.
/// Everything is refetched on every (re)connect, so a missed event heals itself.
@MainActor @Observable
final class InboxStore {
    var open: [Question] = []
    var answered: [Question] = []
    var apps: [AppSummary] = []
    var graphs: [String: AppGraph] = [:]
    var activeApp: String?
    var connected = false
    var lastError: String?
    var serverURL: URL

    @ObservationIgnored private var appSyncTask: Task<Void, Never>?
    @ObservationIgnored private var appsGen: UInt64 = 0
    @ObservationIgnored private var graphGen: [String: UInt64] = [:]

    init(serverURL: URL) {
        self.serverURL = serverURL
    }

    private var client: APIClient { APIClient(baseURL: serverURL) }

    /// Runs until the task is cancelled: fetch everything, follow events, reconnect after 2 s.
    func run() async {
        defer { appSyncTask?.cancel() }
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
        let (openList, answeredList, appList) = try await (o, a, fetchedApps)
        open = openList
        answered = answeredList
        setApps(appList, generation: listGen)
        if let app = activeApp {
            let gGen = nextGraphGen(for: app)
            if let g = try? await client.appGraph(app: app) {
                setGraph(g, for: app, generation: gGen)
            }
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

    func apply(_ event: ServerEvent) {
        if let q = event.question {
            apply(q)
        }
        // Any task, dependency, or question event may affect app counts and the open graph.
        if event.task != nil || event.dependency != nil || event.question != nil {
            scheduleAppSync()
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

    func orchestrate(app: String) async throws {
        try await client.orchestrate(app: app)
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
            let gGen = app.map { self.nextGraphGen(for: $0) }
            async let refreshedApps: [AppSummary]? = try? c.apps()
            async let refreshedGraph: AppGraph? = {
                guard let app else { return nil }
                return try? await c.appGraph(app: app)
            }()
            let (list, graph) = await (refreshedApps, refreshedGraph)
            guard !Task.isCancelled else { return }
            if let list {
                self.setApps(list, generation: listGen)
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
        async let fetchedApps = client.apps()
        async let g = client.appGraph(app: app)
        let (list, graph) = try await (fetchedApps, g)
        setApps(list, generation: listGen)
        setGraph(graph, for: app, generation: gGen)
    }

    private func setApps(_ list: [AppSummary], generation: UInt64) {
        guard generation == appsGen else { return }
        apps = list.sorted { $0.app.localizedCaseInsensitiveCompare($1.app) == .orderedAscending }
    }

    private func setGraph(_ graph: AppGraph, for app: String, generation: UInt64) {
        guard generation == graphGen[app] else { return }
        graphs[app] = graph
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
