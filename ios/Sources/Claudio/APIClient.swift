import Foundation
import ClaudioCore

enum AnswerResult: Sendable {
    case saved(Question)
    /// Someone answered first (usually the terminal); this is the stored answer.
    case alreadyAnswered(Question)
}

struct APIError: LocalizedError {
    var message: String
    /// The HTTP status when the server answered with an error status.
    var statusCode: Int? = nil
    /// The task as the server holds it, on a refused transition (409).
    var task: ClaudioTask? = nil
    var errorDescription: String? { message }
}

/// HTTP and WebSocket access to claudio-server.
struct APIClient: Sendable {
    var baseURL: URL

    func questions(status: String) async throws -> [Question] {
        guard var comps = URLComponents(url: baseURL.appending(path: "api/questions"), resolvingAgainstBaseURL: false) else {
            throw APIError(message: "invalid server URL")
        }
        comps.queryItems = [URLQueryItem(name: "status", value: status)]
        guard let url = comps.url else {
            throw APIError(message: "invalid server URL")
        }
        let (data, response) = try await URLSession.shared.data(from: url)
        try check(response, data)
        return try JSON.decoder.decode([Question].self, from: data)
    }

    func answer(_ id: Int64, _ answer: Answer) async throws -> AnswerResult {
        var req = URLRequest(url: baseURL.appending(path: "api/questions/\(id)/answer"))
        req.httpMethod = "POST"
        req.setValue("application/json", forHTTPHeaderField: "Content-Type")
        req.httpBody = try JSON.encoder.encode(answer)
        let (data, response) = try await URLSession.shared.data(for: req)
        if (response as? HTTPURLResponse)?.statusCode == 409 {
            return .alreadyAnswered(try JSON.decoder.decode(Question.self, from: data))
        }
        try check(response, data)
        return .saved(try JSON.decoder.decode(Question.self, from: data))
    }

    func registerDevice(_ registration: DeviceRegistration) async throws {
        var req = URLRequest(url: baseURL.appending(path: "api/devices"))
        req.httpMethod = "POST"
        req.setValue("application/json", forHTTPHeaderField: "Content-Type")
        req.httpBody = try JSON.encoder.encode(registration)
        let (data, response) = try await URLSession.shared.data(for: req)
        try check(response, data)
    }

    func apps() async throws -> [AppSummary] {
        let (data, response) = try await URLSession.shared.data(from: APIRoutes.apps(baseURL))
        try check(response, data)
        return try JSON.decoder.decode([AppSummary].self, from: data)
    }

    func appGraph(app: String) async throws -> AppGraph {
        let (data, response) = try await URLSession.shared.data(from: APIRoutes.appGraph(baseURL, app: app))
        try check(response, data)
        return try JSON.decoder.decode(AppGraph.self, from: data)
    }

    /// The app's projects; task rows use their titles.
    func projects(app: String) async throws -> [Project] {
        let (data, response) = try await URLSession.shared.data(from: APIRoutes.projects(baseURL, app: app))
        try check(response, data)
        return try JSON.decoder.decode([Project].self, from: data)
    }

    /// Reviews of one status (open, revising or decided), newest first; nil lists them all.
    /// A server from before async reviews answers 404: that is just "no reviews".
    func reviews(status: String? = nil) async throws -> [Review] {
        let (data, response) = try await URLSession.shared.data(from: APIRoutes.reviews(baseURL, status: status))
        if (response as? HTTPURLResponse)?.statusCode == 404 { return [] }
        try check(response, data)
        return try JSON.decoder.decode([Review].self, from: data)
    }

    /// Removes a decided or superseded review from history (409 while open or revising).
    func deleteReview(_ id: Int64) async throws {
        var req = URLRequest(url: APIRoutes.review(baseURL, id: id))
        req.httpMethod = "DELETE"
        let (data, response) = try await URLSession.shared.data(for: req)
        try check(response, data)
    }

    /// Every task that is not cancelled; the Inbox uses it to title and label task groups.
    func tasks() async throws -> [ClaudioTask] {
        let (data, response) = try await URLSession.shared.data(from: APIRoutes.tasks(baseURL))
        try check(response, data)
        return try JSON.decoder.decode([ClaudioTask].self, from: data)
    }

    /// A page of done tasks, newest first; a server without paging answers its plain list.
    /// One page of done tasks, or of ranked search hits when `query` is non-blank.
    func doneTasksPage(limit: Int, before: String?, query: String? = nil) async throws -> TaskPageResponse {
        let url = APIRoutes.doneTasksPage(baseURL, limit: limit, before: before, query: query)
        let (data, response) = try await URLSession.shared.data(from: url)
        try check(response, data)
        return try TaskPageResponse.decode(data)
    }

    func createTask(_ body: CreateTaskRequest) async throws -> ClaudioTask {
        try await sendJSON(method: "POST", path: "api/tasks", body: body)
    }

    func updateTask(_ id: Int64, _ body: UpdateTaskRequest) async throws -> ClaudioTask {
        try await sendJSON(method: "PATCH", path: "api/tasks/\(id)", body: body)
    }

    /// Fires a trigger on a task (POST api/tasks/{id}/transitions/{trigger}) and returns the task
    /// as the server holds it afterwards. Throws an APIError with the server's message and,
    /// for a 409, the task as it stands.
    func fire(_ id: Int64, trigger: String) async throws -> ClaudioTask {
        var req = URLRequest(url: APIRoutes.transition(baseURL, id: id, trigger: trigger))
        req.httpMethod = "POST"
        req.setValue("application/json", forHTTPHeaderField: "Content-Type")
        req.httpBody = try JSON.encoder.encode(TransitionRequest())
        let (data, response) = try await URLSession.shared.data(for: req)
        try check(response, data)
        return try JSON.decoder.decode(ClaudioTask.self, from: data)
    }

    /// Puts a draft or queued task on hold while it is edited, or refreshes the hold's lease
    /// (the server's default lease). Throws an APIError with statusCode 409 once the task started.
    func holdTask(_ id: Int64) async throws -> ClaudioTask {
        try await post(APIRoutes.holdTask(baseURL, id: id))
    }

    /// Ends a hold, restoring the task's previous status; a no-op when it is not on hold.
    func releaseTask(_ id: Int64) async throws -> ClaudioTask {
        try await post(APIRoutes.releaseTask(baseURL, id: id))
    }

    private func post<Resp: Decodable>(_ url: URL) async throws -> Resp {
        var req = URLRequest(url: url)
        req.httpMethod = "POST"
        let (data, response) = try await URLSession.shared.data(for: req)
        try check(response, data)
        return try JSON.decoder.decode(Resp.self, from: data)
    }

    /// Deletes an answered question; the server answers 409 for an open one.
    func deleteQuestion(_ id: Int64) async throws {
        var req = URLRequest(url: APIRoutes.question(baseURL, id: id))
        req.httpMethod = "DELETE"
        let (data, response) = try await URLSession.shared.data(for: req)
        try check(response, data)
    }

    func deleteTask(_ id: Int64) async throws {
        var req = URLRequest(url: baseURL.appending(path: "api/tasks/\(id)"))
        req.httpMethod = "DELETE"
        let (data, response) = try await URLSession.shared.data(for: req)
        try check(response, data)
    }

    func completeTask(_ id: Int64, summary: String? = nil) async throws -> ClaudioTask {
        try await sendJSON(method: "POST", path: "api/tasks/\(id)/complete", body: CompleteTaskRequest(summary: summary))
    }

    func addDependency(taskId: Int64, _ body: AddDependencyRequest) async throws -> TaskDependency {
        try await sendJSON(method: "POST", path: "api/tasks/\(taskId)/dependencies", body: body)
    }

    func deleteDependency(_ id: Int64) async throws {
        var req = URLRequest(url: baseURL.appending(path: "api/dependencies/\(id)"))
        req.httpMethod = "DELETE"
        let (data, response) = try await URLSession.shared.data(for: req)
        try check(response, data)
    }

    /// Approves every draft task of a project.
    func approveProject(_ id: Int64) async throws {
        var req = URLRequest(url: APIRoutes.approveProject(baseURL, id: id))
        req.httpMethod = "POST"
        let (data, response) = try await URLSession.shared.data(for: req)
        try check(response, data)
    }

    func orchestrateJobs() async throws -> OrchestrateQueue {
        let (data, response) = try await URLSession.shared.data(from: APIRoutes.orchestrateJobs(baseURL))
        try check(response, data)
        return try JSON.decoder.decode(OrchestrateQueue.self, from: data)
    }

    /// Puts a failed job back in the queue. A 409 means the job is no longer failed (someone
    /// retried it first) and carries the job as it is now, so both answers return the job.
    func retryOrchestrateJob(_ id: Int64) async throws -> OrchestrateJob {
        var req = URLRequest(url: APIRoutes.retryOrchestrateJob(baseURL, id: id))
        req.httpMethod = "POST"
        let (data, response) = try await URLSession.shared.data(for: req)
        if (response as? HTTPURLResponse)?.statusCode != 409 {
            try check(response, data)
        }
        return try JSON.decoder.decode(OrchestrateJob.self, from: data)
    }

    func appFolders() async throws -> [String] {
        let (data, response) = try await URLSession.shared.data(from: APIRoutes.appFolders(baseURL))
        try check(response, data)
        return try JSON.decoder.decode(AppFolders.self, from: data).apps
    }

    func pickApp(text: String) async throws -> PickAppResult {
        var req = URLRequest(url: APIRoutes.pickApp(baseURL), timeoutInterval: 12)
        req.httpMethod = "POST"
        req.setValue("application/json", forHTTPHeaderField: "Content-Type")
        req.httpBody = try JSON.encoder.encode(PickAppRequest(text: text))
        let (data, response) = try await URLSession.shared.data(for: req)
        try check(response, data)
        return try JSON.decoder.decode(PickAppResult.self, from: data)
    }

    /// The model settings tasks launch with, or nil when the server is too old to have them.
    func modelSettings() async throws -> ModelSettings? {
        let (data, response) = try await URLSession.shared.data(from: APIRoutes.modelSettings(baseURL))
        if let http = response as? HTTPURLResponse, ModelSettingsEdit.isMissingEndpoint(statusCode: http.statusCode) {
            return nil
        }
        try check(response, data)
        return try JSON.decoder.decode(ModelSettings.self, from: data)
    }

    /// Available models and efforts discovered from the agent CLIs, or nil when the server
    /// does not expose the endpoint yet.
    func availableModels() async throws -> AvailableModels? {
        let (data, response) = try await URLSession.shared.data(from: APIRoutes.availableModels(baseURL))
        if let http = response as? HTTPURLResponse, ModelSettingsEdit.isMissingEndpoint(statusCode: http.statusCode) {
            return nil
        }
        try check(response, data)
        return try JSON.decoder.decode(AvailableModels.self, from: data)
    }

    /// Saves the keys the update sets; the server answers the full settings.
    func updateModelSettings(_ update: ModelSettingsUpdate) async throws -> ModelSettings {
        var req = URLRequest(url: APIRoutes.modelSettings(baseURL))
        req.httpMethod = "PUT"
        req.setValue("application/json", forHTTPHeaderField: "Content-Type")
        req.httpBody = try JSON.encoder.encode(update)
        let (data, response) = try await URLSession.shared.data(for: req)
        if let http = response as? HTTPURLResponse, ModelSettingsEdit.isMissingEndpoint(statusCode: http.statusCode) {
            throw APIError(message: "This server has no model settings. Update claudio-server.")
        }
        try check(response, data)
        return try JSON.decoder.decode(ModelSettings.self, from: data)
    }

    /// The agent cap settings, or nil when the server is too old to have them.
    func agentSettings() async throws -> AgentSettings? {
        let (data, response) = try await URLSession.shared.data(from: APIRoutes.agentSettings(baseURL))
        if let http = response as? HTTPURLResponse, ModelSettingsEdit.isMissingEndpoint(statusCode: http.statusCode) {
            return nil
        }
        try check(response, data)
        return try JSON.decoder.decode(AgentSettings.self, from: data)
    }

    /// Saves max_agents (0 clears it); the server answers the new agent settings.
    func updateAgentSettings(_ update: AgentSettingsUpdate) async throws -> AgentSettings {
        var req = URLRequest(url: APIRoutes.agentSettings(baseURL))
        req.httpMethod = "PUT"
        req.setValue("application/json", forHTTPHeaderField: "Content-Type")
        req.httpBody = try JSON.encoder.encode(update)
        let (data, response) = try await URLSession.shared.data(for: req)
        if let http = response as? HTTPURLResponse, ModelSettingsEdit.isMissingEndpoint(statusCode: http.statusCode) {
            throw APIError(message: "This server doesn't support the agent limit yet. Update claudio-server.")
        }
        try check(response, data)
        return try JSON.decoder.decode(AgentSettings.self, from: data)
    }

    private func sendJSON<Body: Encodable, Resp: Decodable>(method: String, path: String, body: Body) async throws -> Resp {
        var req = URLRequest(url: baseURL.appending(path: path))
        req.httpMethod = method
        req.setValue("application/json", forHTTPHeaderField: "Content-Type")
        req.httpBody = try JSON.encoder.encode(body)
        let (data, response) = try await URLSession.shared.data(for: req)
        try check(response, data)
        return try JSON.decoder.decode(Resp.self, from: data)
    }

    /// Streams server events until the socket closes or fails.
    func events() -> AsyncThrowingStream<ServerEvent, Error> {
        guard var comps = URLComponents(url: baseURL.appending(path: "ws"), resolvingAgainstBaseURL: false) else {
            return AsyncThrowingStream { $0.finish(throwing: APIError(message: "invalid server URL")) }
        }
        comps.scheme = comps.scheme == "https" ? "wss" : "ws"
        guard let url = comps.url else {
            return AsyncThrowingStream { $0.finish(throwing: APIError(message: "invalid server URL")) }
        }
        let task = URLSession.shared.webSocketTask(with: url)
        return AsyncThrowingStream { continuation in
            task.resume()
            let reader = Task {
                do {
                    while true {
                        let message = try await task.receive()
                        let data: Data
                        switch message {
                        case .string(let s): data = Data(s.utf8)
                        case .data(let d): data = d
                        @unknown default: continue
                        }
                        continuation.yield(try JSON.decoder.decode(ServerEvent.self, from: data))
                    }
                } catch {
                    continuation.finish(throwing: error)
                }
            }
            continuation.onTermination = { _ in
                reader.cancel()
                task.cancel(with: .goingAway, reason: nil)
            }
        }
    }

    private func check(_ response: URLResponse, _ data: Data) throws {
        guard let http = response as? HTTPURLResponse else { throw APIError(message: "no HTTP response") }
        guard (200..<300).contains(http.statusCode) else {
            if http.statusCode == 409, let refusal = TransitionRefusal.decode(data) {
                throw APIError(message: refusal.error, statusCode: 409, task: refusal.task)
            }
            let body = String(data: data, encoding: .utf8) ?? ""
            throw APIError(message: "server \(http.statusCode): \(body)", statusCode: http.statusCode)
        }
    }
}
