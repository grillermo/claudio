import Foundation
import ClaudioCore
import Observation

/// The app's state: open and answered cards, kept in sync over the WebSocket.
/// Everything is refetched on every (re)connect, so a missed event heals itself.
@MainActor @Observable
final class InboxStore {
    var open: [Question] = []
    var answered: [Question] = []
    var projects: [ProjectSummary] = []
    var graphs: [String: ProjectGraph] = [:]
    var activeProject: String?
    var connected = false
    var lastError: String?
    var serverURL: URL

    init(serverURL: URL) {
        self.serverURL = serverURL
    }

    private var client: APIClient { APIClient(baseURL: serverURL) }

    /// Runs until the task is cancelled: fetch everything, follow events, reconnect after 2 s.
    func run() async {
        while !Task.isCancelled {
            do {
                try await refresh()
                connected = true
                for try await event in client.events() {
                    await apply(event)
                }
            } catch {
                lastError = error.localizedDescription
            }
            connected = false
            try? await Task.sleep(for: .seconds(2))
        }
    }

    func refresh() async throws {
        async let o = client.questions(status: "open")
        async let a = client.questions(status: "answered")
        async let p = client.projects()
        let (openList, answeredList, projectList) = try await (o, a, p)
        open = openList
        answered = answeredList
        projects = projectList.sorted { $0.project.localizedCaseInsensitiveCompare($1.project) == .orderedAscending }
        if let proj = activeProject {
            graphs[proj] = try await client.projectGraph(project: proj)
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

    func apply(_ event: ServerEvent) async {
        if let q = event.question {
            apply(q)
        }
        // Any task, dependency, or question event may affect project counts and the open graph.
        if event.task != nil || event.dependency != nil || event.question != nil {
            if let refreshed = try? await client.projects() {
                projects = refreshed.sorted { $0.project.localizedCaseInsensitiveCompare($1.project) == .orderedAscending }
            }
            if let proj = activeProject {
                if let g = try? await client.projectGraph(project: proj) {
                    graphs[proj] = g
                }
            }
        }
    }

    func loadGraph(project: String) async throws {
        activeProject = project
        graphs[project] = try await client.projectGraph(project: project)
    }

    func createTask(project: String, title: String?, prompt: String) async throws -> ClaudioTask {
        let t = try await client.createTask(CreateTaskRequest(project: project, title: title, prompt: prompt))
        try? await refreshProject(project)
        return t
    }

    func updateTask(_ id: Int64, project: String, title: String? = nil, prompt: String? = nil, status: String? = nil) async throws {
        _ = try await client.updateTask(id, UpdateTaskRequest(title: title, prompt: prompt, status: status))
        try? await refreshProject(project)
    }

    func completeTask(_ id: Int64, project: String, summary: String? = nil) async throws {
        _ = try await client.completeTask(id, summary: summary)
        try? await refreshProject(project)
    }

    func addDependency(taskId: Int64, project: String, depKind: String, depId: Int64, reason: String? = nil) async throws {
        _ = try await client.addDependency(taskId: taskId, AddDependencyRequest(depKind: depKind, depId: depId, source: "user", reason: reason))
        try? await refreshProject(project)
    }

    func deleteDependency(_ id: Int64, project: String) async throws {
        try await client.deleteDependency(id)
        try? await refreshProject(project)
    }

    func orchestrate(project: String) async throws {
        try await client.orchestrate(project: project)
    }

    private func refreshProject(_ project: String) async throws {
        async let ps = client.projects()
        async let g = client.projectGraph(project: project)
        let (list, graph) = try await (ps, g)
        projects = list.sorted { $0.project.localizedCaseInsensitiveCompare($1.project) == .orderedAscending }
        graphs[project] = graph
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
