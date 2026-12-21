import Foundation

/// Mirrors claudio-server's task and dependency graph JSON (internal/model/model.go).
/// Keys are snake_case on the wire.
public struct ClaudioTask: Codable, Identifiable, Hashable, Sendable {
    public var id: Int64
    public var project: String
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

    public init(
        id: Int64,
        project: String,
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
        completedAt: Date? = nil
    ) {
        self.id = id
        self.project = project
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
    }

    public var displayStatus: String {
        if status == "running" && waitingForAnswer { return "waiting" }
        return status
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

public struct GraphNode: Codable, Identifiable, Hashable, Sendable {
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

public struct GraphEdge: Codable, Identifiable, Hashable, Sendable {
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

public struct ProjectSummary: Codable, Identifiable, Hashable, Sendable {
    public var project: String
    public var draft: Int
    public var queued: Int
    public var running: Int
    public var waitingForAnswer: Int
    public var needsReview: Int
    public var openQuestions: Int

    public var id: String { project }

    public init(
        project: String,
        draft: Int = 0,
        queued: Int = 0,
        running: Int = 0,
        waitingForAnswer: Int = 0,
        needsReview: Int = 0,
        openQuestions: Int = 0
    ) {
        self.project = project
        self.draft = draft
        self.queued = queued
        self.running = running
        self.waitingForAnswer = waitingForAnswer
        self.needsReview = needsReview
        self.openQuestions = openQuestions
    }
}

public struct ProjectGraph: Codable, Hashable, Sendable {
    public var project: String
    public var nodes: [GraphNode]
    public var edges: [GraphEdge]

    public init(project: String, nodes: [GraphNode] = [], edges: [GraphEdge] = []) {
        self.project = project
        self.nodes = nodes
        self.edges = edges
    }
}

public struct CreateTaskRequest: Codable, Hashable, Sendable {
    public var project: String
    public var title: String?
    public var prompt: String

    public init(project: String, title: String? = nil, prompt: String) {
        self.project = project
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
