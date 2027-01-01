import Foundation
import ClaudioCore

enum AnswerResult: Sendable {
    case saved(Question)
    /// Someone answered first (usually the terminal); this is the stored answer.
    case alreadyAnswered(Question)
}

enum RunLoopResult: Sendable {
    case started(RunLoopResponse)
    /// Another run of this loop is already open (HTTP 409).
    case alreadyOpen(LoopOpenConflict)
}

struct APIError: LocalizedError {
    var message: String
    /// The HTTP status when the server answered with an error status.
    var statusCode: Int? = nil
    /// The task as the server holds it, on a refused transition (409).
    var task: ClaudioTask? = nil
    /// Why it was refused (TransitionRefusal.code).
    var code = ""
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
        let (data, response) = try await send(req)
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
        let (data, response) = try await send(req)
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

    /// Every project across all apps, newest first; nil when an older server answers 404.
    func allProjects() async throws -> [Project]? {
        try await getOptional([Project].self, APIRoutes.allProjects(baseURL))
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
        let (data, response) = try await send(req)
        try check(response, data)
    }

    /// Every task that is not cancelled; the Inbox uses it to title and label task groups.
    func tasks() async throws -> [ClaudioTask] {
        let (data, response) = try await URLSession.shared.data(from: APIRoutes.tasks(baseURL))
        try check(response, data)
        return try JSON.decoder.decode([ClaudioTask].self, from: data)
    }

    /// The done tasks seen on any device; nil from a server that does not keep them.
    func taskViews() async throws -> TaskViews? {
        let (data, response) = try await URLSession.shared.data(from: baseURL.appending(path: "api/task-views"))
        if (response as? HTTPURLResponse)?.statusCode == 404 { return nil }
        try check(response, data)
        return try JSON.decoder.decode(TaskViews.self, from: data)
    }

    func addTaskViews(_ views: TaskViews) async throws {
        var req = URLRequest(url: baseURL.appending(path: "api/task-views"))
        req.httpMethod = "POST"
        req.setValue("application/json", forHTTPHeaderField: "Content-Type")
        req.httpBody = try JSON.encoder.encode(views)
        let (data, response) = try await send(req)
        try check(response, data)
    }

    /// One task in any status, also cancelled; an APIError with status 404 when it was deleted.
    func task(_ id: Int64) async throws -> ClaudioTask {
        let (data, response) = try await URLSession.shared.data(from: baseURL.appending(path: "api/tasks/\(id)"))
        try check(response, data)
        return try JSON.decoder.decode(ClaudioTask.self, from: data)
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
        var req = URLRequest(url: baseURL.appending(path: "api/tasks"))
        req.httpMethod = "POST"
        req.setValue("application/json", forHTTPHeaderField: "Content-Type")
        req.httpBody = try JSON.encoder.encode(body)
        let (data, response) = try await send(req)
        try check(response, data)
        if let message = TaskImageSend.droppedImagesError(sent: body.images ?? [], reply: data) {
            throw APIError(message: message)
        }
        return try JSON.decoder.decode(ClaudioTask.self, from: data)
    }

    /// Stores an image for a task about to be created. Repeating it is harmless.
    func uploadTaskImage(_ image: TaskImage, data: Data) async throws {
        var req = URLRequest(url: APIRoutes.taskImage(baseURL, sha256: image.sha256))
        req.httpMethod = "PUT"
        req.setValue(image.format.mime, forHTTPHeaderField: "Content-Type")
        req.httpBody = data
        let (body, response) = try await send(req)
        guard let http = response as? HTTPURLResponse else { throw APIError(message: "no HTTP response") }
        if let message = TaskImageSend.uploadError(statusCode: http.statusCode, body: body) {
            throw APIError(message: message, statusCode: http.statusCode)
        }
    }

    func updateTask(_ id: Int64, _ body: UpdateTaskRequest) async throws -> ClaudioTask {
        try await sendJSON(method: "PATCH", path: "api/tasks/\(id)", body: body)
    }

    /// Makes the queued tasks run in this order; answers the ones that are still queued.
    func setTaskOrder(_ ids: [Int64]) async throws -> [ClaudioTask] {
        try await putOrder(ids, to: APIRoutes.taskOrder(baseURL))
    }

    /// Makes the orchestrator place the drafts in this order; answers the ones that still wait.
    func setPlacementOrder(_ ids: [Int64]) async throws -> [ClaudioTask] {
        try await putOrder(ids, to: APIRoutes.placementOrder(baseURL))
    }

    private func putOrder(_ ids: [Int64], to url: URL) async throws -> [ClaudioTask] {
        var req = URLRequest(url: url)
        req.httpMethod = "PUT"
        req.setValue("application/json", forHTTPHeaderField: "Content-Type")
        req.httpBody = try JSON.encoder.encode(TaskOrderRequest(taskIds: ids))
        let (data, response) = try await send(req)
        if let http = response as? HTTPURLResponse, ModelSettingsEdit.isMissingEndpoint(statusCode: http.statusCode) {
            throw APIError(message: "This server can't reorder tasks yet. Update claudio-server.")
        }
        try check(response, data)
        return try JSON.decoder.decode([ClaudioTask].self, from: data)
    }

    /// Fires a trigger on a task (POST api/tasks/{id}/transitions/{trigger}) and returns the task
    /// as the server holds it afterwards. Throws an APIError with the server's message and,
    /// for a 409, the task as it stands.
    func fire(_ id: Int64, trigger: String, _ body: TransitionRequest) async throws -> ClaudioTask {
        var req = URLRequest(url: APIRoutes.transition(baseURL, id: id, trigger: trigger))
        req.httpMethod = "POST"
        req.setValue("application/json", forHTTPHeaderField: "Content-Type")
        req.httpBody = try JSON.encoder.encode(body)
        let (data, response) = try await send(req)
        try check(response, data)
        return try JSON.decoder.decode(ClaudioTask.self, from: data)
    }

    /// Deletes an answered question; the server answers 409 for an open one.
    func deleteQuestion(_ id: Int64) async throws {
        var req = URLRequest(url: APIRoutes.question(baseURL, id: id))
        req.httpMethod = "DELETE"
        let (data, response) = try await send(req)
        try check(response, data)
    }

    func deleteTask(_ id: Int64, expectedRevision: Int64?) async throws {
        var req = URLRequest(url: APIRoutes.deleteTask(baseURL, id: id, expectedRevision: expectedRevision))
        req.httpMethod = "DELETE"
        let (data, response) = try await send(req)
        try check(response, data)
    }

    func addDependency(taskId: Int64, _ body: AddDependencyRequest) async throws -> TaskDependency {
        try await sendJSON(method: "POST", path: "api/tasks/\(taskId)/dependencies", body: body)
    }

    /// Replaces the edge with one that `body.taskId` waits on, in one step on the server.
    func repointDependency(_ id: Int64, _ body: RepointDependencyRequest) async throws -> TaskDependency {
        try await sendJSON(method: "PATCH", path: "api/dependencies/\(id)", body: body)
    }

    func deleteDependency(_ id: Int64) async throws {
        var req = URLRequest(url: baseURL.appending(path: "api/dependencies/\(id)"))
        req.httpMethod = "DELETE"
        let (data, response) = try await send(req)
        try check(response, data)
    }

    /// Queues the project's drafts in `taskIDs`; a server from before task_ids queues them all.
    func approveProject(_ id: Int64, taskIDs: [Int64]) async throws {
        var req = URLRequest(url: APIRoutes.approveProject(baseURL, id: id))
        req.httpMethod = "POST"
        req.setValue("application/json", forHTTPHeaderField: "Content-Type")
        req.httpBody = try JSON.encoder.encode(ApproveProjectRequest(taskIds: taskIDs))
        let (data, response) = try await send(req)
        try check(response, data)
    }

    /// Queues an orchestrator pass with the user's feedback on the whole project.
    func submitProjectFeedback(projectID: Int64, _ body: ProjectFeedbackRequest) async throws -> OrchestrateJob {
        var req = URLRequest(url: APIRoutes.projectFeedback(baseURL, id: projectID))
        req.httpMethod = "POST"
        req.setValue("application/json", forHTTPHeaderField: "Content-Type")
        req.httpBody = try JSON.encoder.encode(body)
        let (data, response) = try await send(req)
        if let http = response as? HTTPURLResponse,
           ProjectFeedbackError.isMissingEndpoint(statusCode: http.statusCode, body: data) {
            throw APIError(message: ProjectFeedbackError.unsupportedMessage, statusCode: http.statusCode)
        }
        try check(response, data)
        return try JSON.decoder.decode(OrchestrateJob.self, from: data)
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
        let (data, response) = try await send(req)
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

    /// The user's skills from `GET /api/skills`, with `app`'s local ones when given, or empty on
    /// an older server (404).
    func skills(app: String?) async throws -> [Skill] {
        try await getOptional(SkillList.self, APIRoutes.skills(baseURL, app: app))?.skills ?? []
    }

    func pickApp(text: String) async throws -> PickAppResult {
        var req = URLRequest(url: APIRoutes.pickApp(baseURL), timeoutInterval: 12)
        req.httpMethod = "POST"
        req.setValue("application/json", forHTTPHeaderField: "Content-Type")
        req.httpBody = try JSON.encoder.encode(PickAppRequest(text: text))
        let (data, response) = try await send(req)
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
        let (data, response) = try await send(req)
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
        let (data, response) = try await send(req)
        if let http = response as? HTTPURLResponse, ModelSettingsEdit.isMissingEndpoint(statusCode: http.statusCode) {
            throw APIError(message: "This server doesn't support the agent limit yet. Update claudio-server.")
        }
        try check(response, data)
        return try JSON.decoder.decode(AgentSettings.self, from: data)
    }

    /// The profile explainer tasks get, or nil when the server is too old to have it.
    func explainerSettings() async throws -> ExplainerSettings? {
        let (data, response) = try await URLSession.shared.data(from: APIRoutes.explainerSettings(baseURL))
        if let http = response as? HTTPURLResponse, ModelSettingsEdit.isMissingEndpoint(statusCode: http.statusCode) {
            return nil
        }
        try check(response, data)
        return try JSON.decoder.decode(ExplainerSettings.self, from: data)
    }

    /// Replaces the profile (empty clears it); the server answers what it saved.
    func updateExplainerSettings(_ settings: ExplainerSettings) async throws -> ExplainerSettings {
        var req = URLRequest(url: APIRoutes.explainerSettings(baseURL))
        req.httpMethod = "PUT"
        req.setValue("application/json", forHTTPHeaderField: "Content-Type")
        req.httpBody = try JSON.encoder.encode(settings)
        let (data, response) = try await send(req)
        if let http = response as? HTTPURLResponse, ModelSettingsEdit.isMissingEndpoint(statusCode: http.statusCode) {
            throw APIError(message: "This server doesn't support an explainer profile yet. Update claudio-server.")
        }
        try check(response, data)
        return try JSON.decoder.decode(ExplainerSettings.self, from: data)
    }

    /// The task's runs, oldest first. An older server without the route answers 404: no runs.
    func taskRuns(_ id: Int64) async throws -> [TaskRun] {
        try await getOptional([TaskRun].self, APIRoutes.taskRuns(baseURL, id: id)) ?? []
    }

    /// What agents notified about this task, oldest first; empty from a server without the route.
    func taskNotifications(_ id: Int64) async throws -> [TaskNotification] {
        try await getOptional([TaskNotification].self, APIRoutes.taskNotifications(baseURL, id: id)) ?? []
    }

    /// The tests, type checks, linters and builds the task's agent ran; empty from a server
    /// without the route.
    func taskChecks(_ id: Int64) async throws -> [TaskCheck] {
        try await getOptional([TaskCheck].self, APIRoutes.taskChecks(baseURL, id: id)) ?? []
    }

    /// Aggregate statistics, or nil when the server is too old to have `/api/stats`.
    func stats(_ filters: StatsFilters, groupBy: StatsGroupBy?, now: Date = Date()) async throws -> StatsResponse? {
        try await getOptional(StatsResponse.self, APIRoutes.stats(baseURL, filters: filters, groupBy: groupBy, now: now))
    }

    /// The leaderboard for a metric, or nil on an older server.
    func statsTop(_ filters: StatsFilters, metric: StatsTopMetric, limit: Int, now: Date = Date()) async throws -> [TopTask]? {
        try await getOptional([TopTask].self, APIRoutes.statsTop(baseURL, filters: filters, metric: metric, limit: limit, now: now))
    }

    /// One page of tasks with their run stats, or nil on an older server.
    func statsTasks(_ filters: StatsFilters, search: String?, limit: Int, offset: Int,
                    allStatuses: Bool = false, now: Date = Date()) async throws -> StatsTasksPage? {
        try await getOptional(StatsTasksPage.self, APIRoutes.statsTasks(baseURL, filters: filters, search: search,
                                                                        limit: limit, offset: offset,
                                                                        allStatuses: allStatuses, now: now))
    }

    /// What each loop used, or nil on an older server.
    func statsLoops(_ filters: StatsFilters, now: Date = Date()) async throws -> StatsLoopsResponse? {
        try await getOptional(StatsLoopsResponse.self, APIRoutes.statsLoops(baseURL, filters: filters, now: now))
    }

    /// One page of a loop's runs with their usage; nil when the loop or the route does not exist.
    func statsLoopRuns(_ loopID: Int64, filters: StatsFilters, limit: Int, offset: Int,
                       now: Date = Date()) async throws -> StatsLoopRunsPage? {
        try await getOptional(StatsLoopRunsPage.self, APIRoutes.statsLoopRuns(baseURL, loopID: loopID, filters: filters,
                                                                              limit: limit, offset: offset, now: now))
    }

    /// One page of bell notifications, newest first, or nil on an older server (404).
    func bellNotificationsPage(limit: Int, before: String? = nil) async throws -> BellNotificationPage? {
        try await getOptional(BellNotificationPage.self, APIRoutes.bellNotifications(baseURL, limit: limit, before: before))
    }

    /// Marks one bell notification read; nil on 404 (older server or missing id).
    func markBellNotificationRead(_ id: Int64) async throws -> BellNotificationReadResponse? {
        var req = URLRequest(url: APIRoutes.readBellNotification(baseURL, id: id))
        req.httpMethod = "POST"
        let (data, response) = try await send(req)
        if let http = response as? HTTPURLResponse, http.statusCode == 404 { return nil }
        try check(response, data)
        return try JSON.decoder.decode(BellNotificationReadResponse.self, from: data)
    }

    /// Marks every unread bell notification read; nil on 404 (older server).
    func markAllBellNotificationsRead() async throws -> BellNotificationsReadAllResponse? {
        var req = URLRequest(url: APIRoutes.readAllBellNotifications(baseURL))
        req.httpMethod = "POST"
        let (data, response) = try await send(req)
        if let http = response as? HTTPURLResponse, http.statusCode == 404 { return nil }
        try check(response, data)
        return try JSON.decoder.decode(BellNotificationsReadAllResponse.self, from: data)
    }

    /// Active recurring loops, oldest first; nil when an older server answers 404.
    func loops() async throws -> [ClaudioLoop]? {
        try await getOptional([ClaudioLoop].self, APIRoutes.loops(baseURL))
    }

    /// One loop with its recent runs (newest first).
    func loop(slug: String, limit: Int? = nil) async throws -> LoopDetail {
        let (data, response) = try await URLSession.shared.data(from: APIRoutes.loop(baseURL, slug: slug, limit: limit))
        try check(response, data)
        return try JSON.decoder.decode(LoopDetail.self, from: data)
    }

    func createLoop(_ body: CreateLoopRequest) async throws -> ClaudioLoop {
        var req = URLRequest(url: APIRoutes.loops(baseURL))
        req.httpMethod = "POST"
        req.setValue("application/json", forHTTPHeaderField: "Content-Type")
        req.httpBody = try JSON.encoder.encode(body)
        let (data, response) = try await send(req)
        try check(response, data)
        return try JSON.decoder.decode(ClaudioLoop.self, from: data)
    }

    func updateLoop(slug: String, _ body: UpdateLoopRequest) async throws -> ClaudioLoop {
        var req = URLRequest(url: APIRoutes.loop(baseURL, slug: slug))
        req.httpMethod = "PATCH"
        req.setValue("application/json", forHTTPHeaderField: "Content-Type")
        req.httpBody = try JSON.encoder.encode(body)
        let (data, response) = try await send(req)
        try check(response, data)
        return try JSON.decoder.decode(ClaudioLoop.self, from: data)
    }

    func deleteLoop(slug: String) async throws {
        var req = URLRequest(url: APIRoutes.loop(baseURL, slug: slug))
        req.httpMethod = "DELETE"
        let (data, response) = try await send(req)
        try check(response, data)
    }

    func runLoop(slug: String, _ body: RunLoopRequest = RunLoopRequest()) async throws -> RunLoopResult {
        var req = URLRequest(url: APIRoutes.runLoop(baseURL, slug: slug))
        req.httpMethod = "POST"
        req.setValue("application/json", forHTTPHeaderField: "Content-Type")
        req.httpBody = try JSON.encoder.encode(body)
        let (data, response) = try await send(req)
        if (response as? HTTPURLResponse)?.statusCode == 409,
           let conflict = try? JSON.decoder.decode(LoopOpenConflict.self, from: data) {
            return .alreadyOpen(conflict)
        }
        try check(response, data)
        return .started(try JSON.decoder.decode(RunLoopResponse.self, from: data))
    }

    func createLoopTaskAnyway(slug: String, id: Int64) async throws -> AddLoopTaskResponse {
        var req = URLRequest(url: APIRoutes.createLoopTaskAnyway(baseURL, slug: slug, id: id))
        req.httpMethod = "POST"
        let (data, response) = try await send(req)
        try check(response, data)
        return try JSON.decoder.decode(AddLoopTaskResponse.self, from: data)
    }

    /// GET and decode; nil on a 404 (the server does not have the route yet).
    private func getOptional<T: Decodable>(_ type: T.Type, _ url: URL) async throws -> T? {
        let (data, response) = try await URLSession.shared.data(from: url)
        if let http = response as? HTTPURLResponse, http.statusCode == 404 { return nil }
        try check(response, data)
        return try JSON.decoder.decode(T.self, from: data)
    }

    private func sendJSON<Body: Encodable, Resp: Decodable>(method: String, path: String, body: Body) async throws -> Resp {
        var req = URLRequest(url: baseURL.appending(path: path))
        req.httpMethod = method
        req.setValue("application/json", forHTTPHeaderField: "Content-Type")
        req.httpBody = try JSON.encoder.encode(body)
        let (data, response) = try await send(req)
        try check(response, data)
        return try JSON.decoder.decode(Resp.self, from: data)
    }

    /// One step of the live connection.
    enum LiveUpdate: Sendable {
        /// The server answered a ping, so it is sending this socket every event from now on.
        /// Fetch the lists after this: a change made earlier is in them, a later one arrives here.
        case connected
        case event(ServerEvent)
    }

    /// Streams server events until the socket closes, fails or stops answering pings.
    func events() -> AsyncThrowingStream<LiveUpdate, Error> {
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
                        continuation.yield(.event(try JSON.decoder.decode(ServerEvent.self, from: data)))
                    }
                } catch {
                    continuation.finish(throwing: error)
                }
            }
            let pinger = Task {
                do {
                    try await Ping.once { task.sendPing(pongReceiveHandler: $0) }
                    continuation.yield(.connected)
                    while true {
                        try await Task.sleep(for: Ping.interval)
                        try await Ping.once { task.sendPing(pongReceiveHandler: $0) }
                    }
                } catch {
                    continuation.finish(throwing: error)
                }
            }
            continuation.onTermination = { _ in
                reader.cancel()
                pinger.cancel()
                task.cancel(with: .goingAway, reason: nil)
            }
        }
    }

    /// Every request but the plain GETs goes through here, so an update never quits the app
    /// (PendingWrites) before the server answered.
    private func send(_ request: URLRequest) async throws -> (Data, URLResponse) {
        try await PendingWrites.shared.track { try await URLSession.shared.data(for: request) }
    }

    private func check(_ response: URLResponse, _ data: Data) throws {
        guard let http = response as? HTTPURLResponse else { throw APIError(message: "no HTTP response") }
        guard (200..<300).contains(http.statusCode) else {
            if http.statusCode == 409, let refusal = TransitionRefusal.decode(data) {
                throw APIError(message: refusal.error, statusCode: 409, task: refusal.task, code: refusal.code)
            }
            let body = String(data: data, encoding: .utf8) ?? ""
            throw APIError(message: "server \(http.statusCode): \(body)", statusCode: http.statusCode)
        }
    }
}
