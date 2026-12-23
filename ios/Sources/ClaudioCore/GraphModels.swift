import Foundation

/// What a task does (model.TaskKind* in internal/model/model.go). "task" is a plain prompt.
public enum TaskKind: String, Codable, CaseIterable, Hashable, Sendable {
    case task
    case plan    // writes the plan at planPath
    case execute // carries out the plan at planPath
    case deploy  // the project's final task: integrate, deploy, notify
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
    /// "task", "plan", "execute" or "deploy". Optional so a server from before M8 still decodes;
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
    public var summary: String?
    public var error: String?
    public var createdAt: Date
    public var startedAt: Date?
    public var completedAt: Date?
    /// While on_hold: the status a release restores ("draft" or "queued").
    public var prevStatus: String?
    /// While on_hold: when the hold lapses by itself unless the app refreshes it.
    public var holdUntil: Date?
    /// needs_approval: the server's verdict that the task won't run until the user approves it
    /// (or its project). Absent from older servers and when false; read it through
    /// TaskApproval.isNeeded, which falls back to the task's status.
    public var needsApproval: Bool?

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
        summary: String? = nil,
        error: String? = nil,
        createdAt: Date = .now,
        startedAt: Date? = nil,
        completedAt: Date? = nil,
        prevStatus: String? = nil,
        holdUntil: Date? = nil,
        needsApproval: Bool? = nil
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
        self.summary = summary
        self.error = error
        self.createdAt = createdAt
        self.startedAt = startedAt
        self.completedAt = completedAt
        self.prevStatus = prevStatus
        self.holdUntil = holdUntil
        self.needsApproval = needsApproval
    }

    public var displayStatus: String {
        if status == "running" && waitingForAnswer { return "waiting" }
        return status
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

    public var isApproved: Bool { approved ?? false }

    public init(
        id: Int64,
        app: String,
        title: String,
        specPath: String? = nil,
        status: String = "draft",
        linkedProjectId: Int64? = nil,
        approved: Bool? = nil,
        createdAt: Date = .now
    ) {
        self.id = id
        self.app = app
        self.title = title
        self.specPath = specPath
        self.status = status
        self.linkedProjectId = linkedProjectId
        self.approved = approved
        self.createdAt = createdAt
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

    public init(app: String, title: String? = nil, prompt: String) {
        self.app = app
        self.title = title
        self.prompt = prompt
    }
}

public struct UpdateTaskRequest: Codable, Hashable, Sendable {
    public var title: String?
    public var prompt: String?
    public var status: String?

    public init(title: String? = nil, prompt: String? = nil, status: String? = nil) {
        self.title = title
        self.prompt = prompt
        self.status = status
    }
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

public struct CompleteTaskRequest: Codable, Hashable, Sendable {
    public var summary: String?

    public init(summary: String? = nil) {
        self.summary = summary
    }
}

extension AppGraph {
    /// Ids of a project's draft tasks: the ones approving the project queues. A draft on hold
    /// while it is edited counts (the server queues it when the hold ends).
    public func draftTaskIDs(inProject projectID: Int64) -> [Int64] {
        nodes.compactMap { node in
            guard let task = node.task, task.projectId == projectID,
                  TaskHold.effectiveStatus(of: task) == "draft" else { return nil }
            return task.id
        }
    }
}

extension AppGraph {
    /// The graph without done tasks, for the graph view's default filter. A question stays when
    /// an edge ties it to a task still shown, or when no edge ties it to any task; one tied only to
    /// done tasks goes with them. Edges lose a hidden end and go too, and so do projects left with
    /// no task shown. A done task stays, though, when it is the originator of a follow-up still
    /// shown (a "Follow-up to task #N" edge from it to a task that is not done), so the
    /// follow-up never floats unconnected.
    public func hidingDoneTasks() -> AppGraph {
        let allDone = Set(nodes.compactMap { node in
            node.task?.displayStatus == "done" ? node.nodeKey : nil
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
