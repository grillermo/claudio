import Foundation

/// What a task does (model.TaskKind* in internal/model/model.go). "task" is a plain prompt.
public enum TaskKind: String, Codable, CaseIterable, Hashable, Sendable {
    case task
    case plan    // writes the plan at planPath
    case execute // carries out the plan at planPath
    case deploy  // the project's final task: integrate, deploy, notify
    case explainer // explains something to the user; always runs on agy
}

/// One button the server permits on a task (`actions` on every task JSON). The app draws it and
/// fires `trigger` through APIRoutes.transition; it never decides which actions exist.
public struct TaskAction: Codable, Hashable, Sendable, Identifiable {
    public var trigger: String
    /// "default" or "destructive".
    public var style: String
    /// What to ask before firing, when the server wants the user to confirm.
    public var confirm: String?

    public var id: String { trigger }
    public var isDestructive: Bool { style == "destructive" }

    public init(trigger: String, style: String = "default", confirm: String? = nil) {
        self.trigger = trigger
        self.style = style
        self.confirm = confirm
    }
}

/// Mirrors claudio-server's task and dependency graph JSON (internal/model/model.go).
/// Keys are snake_case on the wire.
public struct ClaudioTask: Codable, Identifiable, Hashable, Sendable {
    public var id: Int64
    public var app: String
    /// The project (group of tasks inside the app) this task belongs to, if any.
    public var projectId: Int64?
    /// The name of that project (project_title), sent by servers that have it; read it through
    /// TaskDisplay.projectName.
    public var projectTitle: String?
    /// "task", "plan", "execute", "deploy" or "explainer". Optional so a server from before M8 still decodes;
    /// read it through taskKind.
    public var kind: String?
    /// The plan a plan task writes or an execute task reads.
    public var planPath: String?
    public var title: String
    public var prompt: String
    public var status: String
    public var waitingForAnswer: Bool
    public var orchestratorNeeded: Bool
    public var orchestratorError: String?
    public var runnerMachine: String?
    public var worktreePath: String?
    public var branch: String?
    public var tmuxSession: String?
    /// The agent that runs it: "claude" or "agy".
    public var agent: String?
    /// The model the runner asked for, often an alias; nil for the agent's default.
    public var modelRequested: String?
    /// The model the session's latest call really used. Read both through TaskDetails.runningModel.
    public var modelObserved: String?
    /// The email of the Claude account it runs or ran on; nil when not known and for agy.
    public var account: String?
    public var summary: String?
    public var error: String?
    public var createdAt: Date
    public var startedAt: Date?
    public var completedAt: Date?
    /// While on_hold: the status a release restores ("draft" or "queued").
    public var prevStatus: String?
    /// While on_hold: when the hold lapses by itself unless the app refreshes it.
    public var holdUntil: Date?
    /// The server's verdict that the task won't run until the user approves it (or its project).
    public var needsApproval: Bool
    /// The status to show and group by (`display_status`): a held task shows the status its
    /// release restores. Falls back to `status` only when the server sent none.
    public var displayStatus: String
    /// Whether title and prompt may be edited, and `hold` is permitted (`holdable`).
    public var holdable: Bool
    /// The buttons the server permits, in the order to draw them.
    public var actions: [TaskAction]
    /// Where the task stands among the queued ones: the highest runs first. 0 is the default,
    /// also from a server that sends none.
    public var priority: Int
    /// The user forced it past the agent limit: it runs as soon as nothing it depends on is left,
    /// and takes no slot. False from a server that has no such tasks.
    public var forced: Bool
    /// Where a draft that waits for the orchestrator stands among those of every app: the lowest is
    /// placed first. nil for any other task, and from a server that keeps no such order.
    public var placementOrder: Int64?
    /// The orchestrator pass that runs now is placing this draft.
    public var beingPlaced: Bool
    /// Counts the changes a stale screen must not act on; sent back with edits, actions and
    /// deletes. nil from a server that has none.
    public var revision: Int64?
    /// The review of a proposed project revision that this draft waits on; while set, the draft
    /// cannot be approved and links directly to that review on its project card.
    public var revisionReviewId: Int64?
    /// Optional per-task Claude model override configured when the task was created.
    public var model: String?
    /// Optional per-task effort override configured when the task was created.
    public var effort: String?
    /// Read-only loop id when this task IS a loop run's own task.
    public var loopId: Int64?
    /// Read-only loop slug when this task IS a loop run's own task.
    public var loopSlug: String?

    /// True when this task is a recurring loop run's own task.
    public var isLoopRun: Bool {
        loopId != nil || !(loopSlug?.isEmpty ?? true)
    }

    public init(
        id: Int64,
        app: String,
        projectId: Int64? = nil,
        projectTitle: String? = nil,
        kind: String? = nil,
        planPath: String? = nil,
        title: String = "",
        prompt: String,
        status: String = "draft",
        waitingForAnswer: Bool = false,
        orchestratorNeeded: Bool = false,
        orchestratorError: String? = nil,
        runnerMachine: String? = nil,
        worktreePath: String? = nil,
        branch: String? = nil,
        tmuxSession: String? = nil,
        agent: String? = nil,
        modelRequested: String? = nil,
        modelObserved: String? = nil,
        account: String? = nil,
        summary: String? = nil,
        error: String? = nil,
        createdAt: Date = .now,
        startedAt: Date? = nil,
        completedAt: Date? = nil,
        prevStatus: String? = nil,
        holdUntil: Date? = nil,
        needsApproval: Bool = false,
        displayStatus: String? = nil,
        holdable: Bool = false,
        actions: [TaskAction] = [],
        priority: Int = 0,
        forced: Bool = false,
        placementOrder: Int64? = nil,
        beingPlaced: Bool = false,
        revision: Int64? = nil,
        revisionReviewId: Int64? = nil,
        model: String? = nil,
        effort: String? = nil,
        loopId: Int64? = nil,
        loopSlug: String? = nil
    ) {
        self.id = id
        self.app = app
        self.projectId = projectId
        self.projectTitle = projectTitle
        self.kind = kind
        self.planPath = planPath
        self.title = title
        self.prompt = prompt
        self.status = status
        self.waitingForAnswer = waitingForAnswer
        self.orchestratorNeeded = orchestratorNeeded
        self.orchestratorError = orchestratorError
        self.runnerMachine = runnerMachine
        self.worktreePath = worktreePath
        self.branch = branch
        self.tmuxSession = tmuxSession
        self.agent = agent
        self.modelRequested = modelRequested
        self.modelObserved = modelObserved
        self.account = account
        self.summary = summary
        self.error = error
        self.createdAt = createdAt
        self.startedAt = startedAt
        self.completedAt = completedAt
        self.prevStatus = prevStatus
        self.holdUntil = holdUntil
        self.needsApproval = needsApproval
        self.displayStatus = displayStatus ?? status
        self.holdable = holdable
        self.actions = actions
        self.priority = priority
        self.forced = forced
        self.placementOrder = placementOrder
        self.beingPlaced = beingPlaced
        self.revision = revision
        self.revisionReviewId = revisionReviewId
        self.model = model
        self.effort = effort
        self.loopId = loopId
        self.loopSlug = loopSlug
    }

    /// `displayStatus` plus the "waiting" pill for a running task that asked a question. Pills
    /// and colours only; never use it to decide what the user may do.
    public var badgeStatus: String {
        displayStatus == "running" && waitingForAnswer ? "waiting" : displayStatus
    }

    private enum CodingKeys: String, CodingKey {
        case id, app, projectId, projectTitle, kind, planPath, title, prompt, status
        case waitingForAnswer, orchestratorNeeded, orchestratorError, runnerMachine, worktreePath
        case branch, tmuxSession, summary, error, createdAt, startedAt, completedAt
        case prevStatus, holdUntil, needsApproval, displayStatus, holdable, actions
        case agent, modelRequested, modelObserved, account, priority, forced, placementOrder, beingPlaced, revision
        case revisionReviewId
        case model, effort, loopId, loopSlug
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(Int64.self, forKey: .id)
        app = try c.decode(String.self, forKey: .app)
        projectId = try c.decodeIfPresent(Int64.self, forKey: .projectId)
        projectTitle = try c.decodeIfPresent(String.self, forKey: .projectTitle)
        kind = try c.decodeIfPresent(String.self, forKey: .kind)
        planPath = try c.decodeIfPresent(String.self, forKey: .planPath)
        title = try c.decodeIfPresent(String.self, forKey: .title) ?? ""
        prompt = try c.decode(String.self, forKey: .prompt)
        status = try c.decode(String.self, forKey: .status)
        waitingForAnswer = try c.decodeIfPresent(Bool.self, forKey: .waitingForAnswer) ?? false
        orchestratorNeeded = try c.decodeIfPresent(Bool.self, forKey: .orchestratorNeeded) ?? false
        orchestratorError = try c.decodeIfPresent(String.self, forKey: .orchestratorError)
        runnerMachine = try c.decodeIfPresent(String.self, forKey: .runnerMachine)
        worktreePath = try c.decodeIfPresent(String.self, forKey: .worktreePath)
        branch = try c.decodeIfPresent(String.self, forKey: .branch)
        tmuxSession = try c.decodeIfPresent(String.self, forKey: .tmuxSession)
        agent = try c.decodeIfPresent(String.self, forKey: .agent)
        modelRequested = try c.decodeIfPresent(String.self, forKey: .modelRequested)
        modelObserved = try c.decodeIfPresent(String.self, forKey: .modelObserved)
        account = try c.decodeIfPresent(String.self, forKey: .account)
        summary = try c.decodeIfPresent(String.self, forKey: .summary)
        error = try c.decodeIfPresent(String.self, forKey: .error)
        createdAt = try c.decode(Date.self, forKey: .createdAt)
        startedAt = try c.decodeIfPresent(Date.self, forKey: .startedAt)
        completedAt = try c.decodeIfPresent(Date.self, forKey: .completedAt)
        prevStatus = try c.decodeIfPresent(String.self, forKey: .prevStatus)
        holdUntil = try c.decodeIfPresent(Date.self, forKey: .holdUntil)
        needsApproval = try c.decodeIfPresent(Bool.self, forKey: .needsApproval) ?? false
        displayStatus = try c.decodeIfPresent(String.self, forKey: .displayStatus) ?? status
        holdable = try c.decodeIfPresent(Bool.self, forKey: .holdable) ?? false
        actions = try c.decodeIfPresent([TaskAction].self, forKey: .actions) ?? []
        priority = try c.decodeIfPresent(Int.self, forKey: .priority) ?? 0
        forced = try c.decodeIfPresent(Bool.self, forKey: .forced) ?? false
        placementOrder = try c.decodeIfPresent(Int64.self, forKey: .placementOrder)
        beingPlaced = try c.decodeIfPresent(Bool.self, forKey: .beingPlaced) ?? false
        revision = try c.decodeIfPresent(Int64.self, forKey: .revision)
        revisionReviewId = try c.decodeIfPresent(Int64.self, forKey: .revisionReviewId)
        model = try c.decodeIfPresent(String.self, forKey: .model)
        effort = try c.decodeIfPresent(String.self, forKey: .effort)
        loopId = try c.decodeIfPresent(Int64.self, forKey: .loopId)
        loopSlug = try c.decodeIfPresent(String.self, forKey: .loopSlug)
    }

    /// The kind, with a missing or unknown value read as a plain task.
    public var taskKind: TaskKind {
        kind.flatMap(TaskKind.init(rawValue:)) ?? .task
    }
}

public struct TaskDependency: Codable, Identifiable, Hashable, Sendable {
    public var id: Int64
    public var taskId: Int64
    public var depKind: String
    public var depId: Int64
    public var source: String
    public var reason: String?
    public var createdAt: Date

    public init(
        id: Int64,
        taskId: Int64,
        depKind: String,
        depId: Int64,
        source: String,
        reason: String? = nil,
        createdAt: Date = .now
    ) {
        self.id = id
        self.taskId = taskId
        self.depKind = depKind
        self.depId = depId
        self.source = source
        self.reason = reason
        self.createdAt = createdAt
    }
}

public struct GraphNode: Codable, Hashable, Sendable {
    public var kind: String
    public var id: Int64
    public var task: ClaudioTask?
    public var question: Question?

    public init(kind: String, id: Int64, task: ClaudioTask? = nil, question: Question? = nil) {
        self.kind = kind
        self.id = id
        self.task = task
        self.question = question
    }

    public var nodeKey: String { "\(kind):\(id)" }
}

public struct GraphEdge: Codable, Hashable, Sendable {
    public var id: Int64?
    public var fromKind: String
    public var fromId: Int64
    public var toKind: String
    public var toId: Int64
    public var source: String
    public var reason: String?

    public init(
        id: Int64? = nil,
        fromKind: String,
        fromId: Int64,
        toKind: String,
        toId: Int64,
        source: String,
        reason: String? = nil
    ) {
        self.id = id
        self.fromKind = fromKind
        self.fromId = fromId
        self.toKind = toKind
        self.toId = toId
        self.source = source
        self.reason = reason
    }

    public var fromKey: String { "\(fromKind):\(fromId)" }
    public var toKey: String { "\(toKind):\(toId)" }
    public var edgeKey: String { "\(fromKey)->\(toKey)#\(id ?? 0)" }
    public var isOrchestrator: Bool { source == "orchestrator" }
    public var isAskedBy: Bool { source == "asked_by" }
}

public struct AppSummary: Codable, Identifiable, Hashable, Sendable {
    public var app: String
    public var draft: Int
    public var queued: Int
    public var running: Int
    public var waitingForAnswer: Int
    public var needsReview: Int
    public var openQuestions: Int

    public var id: String { app }

    public init(
        app: String,
        draft: Int = 0,
        queued: Int = 0,
        running: Int = 0,
        waitingForAnswer: Int = 0,
        needsReview: Int = 0,
        openQuestions: Int = 0
    ) {
        self.app = app
        self.draft = draft
        self.queued = queued
        self.running = running
        self.waitingForAnswer = waitingForAnswer
        self.needsReview = needsReview
        self.openQuestions = openQuestions
    }
}

/// A group of interdependent tasks inside an app, such as one feature (model.Project).
/// The server derives status from the project's tasks: "draft", "active" or "done".
public struct Project: Codable, Identifiable, Hashable, Sendable {
    public var id: Int64
    public var app: String
    public var title: String
    public var specPath: String?
    public var status: String
    /// The finished project this one follows up.
    public var linkedProjectId: Int64?
    /// Set once the user approved the whole project: tasks added to it later run without
    /// asking. Optional so an older server still decodes; read it through isApproved.
    public var approved: Bool?
    public var createdAt: Date
    /// Read-only loop id when this project is a loop run's own project.
    public var loopId: Int64?

    public var isApproved: Bool { approved ?? false }

    public init(
        id: Int64,
        app: String,
        title: String,
        specPath: String? = nil,
        status: String = "draft",
        linkedProjectId: Int64? = nil,
        approved: Bool? = nil,
        createdAt: Date = .now,
        loopId: Int64? = nil
    ) {
        self.id = id
        self.app = app
        self.title = title
        self.specPath = specPath
        self.status = status
        self.linkedProjectId = linkedProjectId
        self.approved = approved
        self.createdAt = createdAt
        self.loopId = loopId
    }
}

public struct AppGraph: Codable, Hashable, Sendable {
    public var app: String
    public var projects: [Project]
    public var nodes: [GraphNode]
    public var edges: [GraphEdge]

    public init(app: String, projects: [Project] = [], nodes: [GraphNode] = [], edges: [GraphEdge] = []) {
        self.app = app
        self.projects = projects
        self.nodes = nodes
        self.edges = edges
    }

    /// The graph without task `id` and its edges: the task moved to another app.
    public func removingTask(_ id: Int64) -> AppGraph {
        let key = GraphNode(kind: "task", id: id).nodeKey
        var graph = self
        graph.nodes.removeAll { $0.nodeKey == key }
        graph.edges.removeAll { $0.fromKey == key || $0.toKey == key }
        return graph
    }

    private enum CodingKeys: String, CodingKey {
        case app, projects, nodes, edges
    }

    /// A server from before M8 sends no "projects"; that reads as none.
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        app = try c.decode(String.self, forKey: .app)
        projects = try c.decodeIfPresent([Project].self, forKey: .projects) ?? []
        nodes = try c.decode([GraphNode].self, forKey: .nodes)
        edges = try c.decode([GraphEdge].self, forKey: .edges)
    }
}

public struct CreateTaskRequest: Codable, Hashable, Sendable {
    public var app: String
    public var title: String?
    public var prompt: String
    /// Names this request, so sending it again after a lost reply is the same task (CreateOnce).
    public var clientKey: String?
    /// The task this one fixes: 409 when it has an open fix task or nothing left to fix.
    public var fixesTaskId: Int64?
    /// The task this one comes from: the one it follows up or fixes. The new task joins that
    /// task's loop run, if it has one. A server from before loops ignores it.
    public var sourceTaskId: Int64?
    /// SHA-256 of the attached images, each uploaded before this request; nil when there are none.
    public var images: [String]?

    public init(
        app: String, title: String? = nil, prompt: String, fixesTaskId: Int64? = nil,
        sourceTaskId: Int64? = nil, images: [String]? = nil
    ) {
        self.app = app
        self.title = title
        self.prompt = prompt
        self.fixesTaskId = fixesTaskId
        self.sourceTaskId = sourceTaskId
        self.images = images
    }
}

/// Gives a sheet's create requests their client key: the same one for as long as the request
/// stays the same, a new one when its app or text changed.
public struct CreateOnce: Sendable {
    private var last: CreateTaskRequest?
    private var key = ""

    public init() {}

    public mutating func stamp(_ request: CreateTaskRequest) -> CreateTaskRequest {
        if request != last {
            last = request
            key = UUID().uuidString
        }
        var stamped = request
        stamped.clientKey = key
        return stamped
    }
}

public struct UpdateTaskRequest: Codable, Hashable, Sendable {
    public var title: String?
    public var prompt: String?
    /// Moves the task to this app (TaskAppChange); a server from before that ignores it.
    public var app: String?
    /// The revision the edit started from: 409 when a field sent here changed since.
    public var baseRevision: Int64?

    public init(title: String? = nil, prompt: String? = nil, app: String? = nil, baseRevision: Int64? = nil) {
        self.title = title
        self.prompt = prompt
        self.app = app
        self.baseRevision = baseRevision
    }
}

/// The body of POST /api/projects/{id}/approve: only the drafts the user saw.
public struct ApproveProjectRequest: Codable, Hashable, Sendable {
    public var taskIds: [Int64]

    public init(taskIds: [Int64]) { self.taskIds = taskIds }
}

/// The body of PUT /api/tasks/order (the queued tasks, the one to run first at the front) and of
/// PUT /api/tasks/placement-order (the drafts to place, the first at the front).
public struct TaskOrderRequest: Codable, Hashable, Sendable {
    public var taskIds: [Int64]

    public init(taskIds: [Int64]) { self.taskIds = taskIds }
}

public struct AddDependencyRequest: Codable, Hashable, Sendable {
    public var depKind: String
    public var depId: Int64
    public var source: String?
    public var reason: String?

    public init(depKind: String, depId: Int64, source: String? = "user", reason: String? = nil) {
        self.depKind = depKind
        self.depId = depId
        self.source = source
        self.reason = reason
    }
}

/// Body of PATCH api/dependencies/{id}: `taskId` waits on the edge's upstream node instead.
public struct RepointDependencyRequest: Codable, Hashable, Sendable {
    public var taskId: Int64

    public init(taskId: Int64) {
        self.taskId = taskId
    }
}

extension Sequence where Element == ClaudioTask {
    /// Ids of a project's draft tasks in this list, as AppGraph.draftTaskIDs(inProject:).
    public func draftTaskIDs(inProject projectID: Int64) -> [Int64] {
        filter { $0.projectId == projectID && $0.displayStatus == "draft" }.map(\.id)
    }
}

extension AppGraph {
    /// Ids of a project's draft tasks: the ones approving the project queues. A draft on hold
    /// while it is edited counts (the server queues it when the hold ends).
    public func draftTaskIDs(inProject projectID: Int64) -> [Int64] {
        nodes.compactMap(\.task).draftTaskIDs(inProject: projectID)
    }
}

extension AppGraph {
    /// The graph without done tasks, for the graph view's default filter. A question stays when
    /// an edge ties it to a task still shown, or when no edge ties it to any task; one tied only to
    /// done tasks goes with them. Edges lose a hidden end and go too, and so do projects left with
    /// no task shown. A done task stays, though, when it is the originator of a follow-up still
    /// shown (a "Follow-up to task #N" edge from it to a task that is not done), so the
    /// follow-up never floats unconnected. A done task in a project that still has an unfinished
    /// task (one neither done nor cancelled) stays too, so a live cluster is always shown whole;
    /// done tasks with no project, or in a project with nothing left to do, go.
    public func hidingDoneTasks() -> AppGraph {
        let liveProjects = Set(nodes.compactMap { node -> Int64? in
            guard let task = node.task, let project = task.projectId,
                  task.displayStatus != "done", task.displayStatus != "cancelled" else { return nil }
            return project
        })
        let allDone = Set(nodes.compactMap { node -> String? in
            guard let task = node.task, task.displayStatus == "done" else { return nil }
            if let project = task.projectId, liveProjects.contains(project) { return nil }
            return node.nodeKey
        })
        guard !allDone.isEmpty else { return self }
        let liveOriginators = Set(edges.compactMap { edge in
            FollowUpContext.isFollowUpEdge(edge) && !allDone.contains(edge.toKey) ? edge.fromKey : nil
        })
        let doneTaskKeys = allDone.subtracting(liveOriginators)

        let taskKeys = Set(nodes.compactMap { $0.kind == "task" ? $0.nodeKey : nil })
        var linkedTasks: [String: (any: Bool, visible: Bool)] = [:]
        for edge in edges {
            for (end, other) in [(edge.fromKey, edge.toKey), (edge.toKey, edge.fromKey)]
            where end.hasPrefix("question:") && taskKeys.contains(other) {
                let seen = linkedTasks[end] ?? (false, false)
                linkedTasks[end] = (true, seen.visible || !doneTaskKeys.contains(other))
            }
        }

        let kept = nodes.filter { node in
            if doneTaskKeys.contains(node.nodeKey) { return false }
            if node.kind == "question", let links = linkedTasks[node.nodeKey] { return links.visible }
            return true
        }
        let keptKeys = Set(kept.map(\.nodeKey))
        let shownProjects = Set(kept.compactMap { $0.task?.projectId })
        return AppGraph(
            app: app,
            projects: projects.filter { shownProjects.contains($0.id) },
            nodes: kept,
            edges: edges.filter { keptKeys.contains($0.fromKey) && keptKeys.contains($0.toKey) }
        )
    }
}

extension AppGraph {
    /// The graph without answered questions: the graph view never draws them, whatever the
    /// done-tasks filter says, since only an open question needs attention. Their edges go too.
    public func hidingAnsweredQuestions() -> AppGraph {
        let kept = nodes.filter { node in
            !(node.kind == "question" && node.question.map { !$0.isOpen } == true)
        }
        guard kept.count != nodes.count else { return self }
        let keptKeys = Set(kept.map(\.nodeKey))
        return AppGraph(
            app: app,
            projects: projects,
            nodes: kept,
            edges: edges.filter { keptKeys.contains($0.fromKey) && keptKeys.contains($0.toKey) }
        )
    }
}

extension AppGraph {
    /// Only the graph `taskID` belongs to, whatever its tasks' statuses, or nil when no such task
    /// is on this graph. With a project that is the project's tasks; without one, the task and
    /// every task that dependency edges connect it to, in either direction (also through a
    /// question they wait on). Questions asked by a kept task, or that one waits on, stay; so do
    /// the edges between kept nodes and the projects of kept tasks. Never empty.
    public func isolated(toTask taskID: Int64) -> AppGraph? {
        guard let root = nodes.first(where: { $0.kind == "task" && $0.id == taskID }) else { return nil }

        var keptTasks: Set<String> = [root.nodeKey]
        if let project = root.task?.projectId {
            keptTasks.formUnion(nodes.filter { $0.task?.projectId == project }.map(\.nodeKey))
        } else {
            var neighbours: [String: [String]] = [:]
            for edge in edges where !edge.isAskedBy {
                neighbours[edge.fromKey, default: []].append(edge.toKey)
                neighbours[edge.toKey, default: []].append(edge.fromKey)
            }
            var pending = [root.nodeKey]
            while let key = pending.popLast() {
                for next in neighbours[key] ?? [] where keptTasks.insert(next).inserted {
                    pending.append(next)
                }
            }
        }

        // Questions hang off the kept tasks by either kind of edge.
        let keptKeys = edges.reduce(into: keptTasks) { keys, edge in
            if edge.toKind == "question", keptTasks.contains(edge.fromKey) { keys.insert(edge.toKey) }
            if edge.fromKind == "question", keptTasks.contains(edge.toKey) { keys.insert(edge.fromKey) }
        }
        let kept = nodes.filter { keptKeys.contains($0.nodeKey) }
        let shownProjects = Set(kept.compactMap { $0.task?.projectId })
        return AppGraph(
            app: app,
            projects: projects.filter { shownProjects.contains($0.id) },
            nodes: kept,
            edges: edges.filter { keptKeys.contains($0.fromKey) && keptKeys.contains($0.toKey) }
        )
    }
}
