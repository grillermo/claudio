import Foundation

/// How a recurring loop fires (`internal/model/loops.go`).
public enum LoopTrigger: String, Codable, CaseIterable, Hashable, Sendable {
    case schedule
    case event

    public var title: String {
        switch self {
        case .schedule: "Schedule"
        case .event: "Event"
        }
    }
}

/// Schedule cadence for a schedule-triggered loop.
public enum LoopScheduleKind: String, Codable, CaseIterable, Hashable, Sendable {
    case daily
    case weekly
    case monthly

    public var title: String {
        switch self {
        case .daily: "Every day"
        case .weekly: "Weekly"
        case .monthly: "Monthly"
        }
    }
}

/// When a schedule-triggered loop fires, in the server's local time zone.
public struct LoopSchedule: Codable, Hashable, Sendable {
    public var kind: LoopScheduleKind
    public var hour: Int
    public var minute: Int
    /// 0 = Sunday ... 6 = Saturday (weekly only).
    public var weekdays: [Int]?
    /// 1 ... 31 (monthly only; clamped to month's last day).
    public var day: Int?

    public init(
        kind: LoopScheduleKind,
        hour: Int,
        minute: Int,
        weekdays: [Int]? = nil,
        day: Int? = nil
    ) {
        self.kind = kind
        self.hour = hour
        self.minute = minute
        self.weekdays = weekdays
        self.day = day
    }
}

/// Compact summary of a loop's latest or currently open run (`model.LoopRunBrief`).
public struct LoopRunBrief: Codable, Hashable, Sendable, Identifiable {
    public var id: Int64
    public var status: String
    public var reason: String
    public var taskId: Int64?
    public var taskStatus: String?
    public var createdAt: Date

    public init(
        id: Int64,
        status: String,
        reason: String = "",
        taskId: Int64? = nil,
        taskStatus: String? = nil,
        createdAt: Date = .now
    ) {
        self.id = id
        self.status = status
        self.reason = reason
        self.taskId = taskId
        self.taskStatus = taskStatus
        self.createdAt = createdAt
    }

    private enum CodingKeys: String, CodingKey {
        case id, status, reason, taskId, taskStatus, createdAt
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(Int64.self, forKey: .id)
        status = try c.decode(String.self, forKey: .status)
        reason = try c.decodeIfPresent(String.self, forKey: .reason) ?? ""
        taskId = try c.decodeIfPresent(Int64.self, forKey: .taskId)
        taskStatus = try c.decodeIfPresent(String.self, forKey: .taskStatus)
        createdAt = try c.decode(Date.self, forKey: .createdAt)
    }
}

/// A saved trigger plus action prompt (`model.Loop` in `internal/model/loops.go`).
public struct ClaudioLoop: Codable, Identifiable, Hashable, Sendable {
    public var id: Int64
    public var slug: String
    public var name: String
    public var enabled: Bool
    public var trigger: LoopTrigger
    public var schedule: LoopSchedule?
    public var app: String
    public var prompt: String
    public var placeholders: [String]
    public var model: String
    public var taskModel: String
    public var nextRunAt: Date?
    public var lastRun: LoopRunBrief?
    public var openRun: LoopRunBrief?
    public var createdAt: Date
    public var updatedAt: Date
    public var deletedAt: Date?

    public var isDeleted: Bool { deletedAt != nil }

    public init(
        id: Int64,
        slug: String,
        name: String,
        enabled: Bool = true,
        trigger: LoopTrigger,
        schedule: LoopSchedule? = nil,
        app: String,
        prompt: String,
        placeholders: [String] = [],
        model: String = "",
        taskModel: String = "",
        nextRunAt: Date? = nil,
        lastRun: LoopRunBrief? = nil,
        openRun: LoopRunBrief? = nil,
        createdAt: Date = .now,
        updatedAt: Date = .now,
        deletedAt: Date? = nil
    ) {
        self.id = id
        self.slug = slug
        self.name = name
        self.enabled = enabled
        self.trigger = trigger
        self.schedule = schedule
        self.app = app
        self.prompt = prompt
        self.placeholders = placeholders
        self.model = model
        self.taskModel = taskModel
        self.nextRunAt = nextRunAt
        self.lastRun = lastRun
        self.openRun = openRun
        self.createdAt = createdAt
        self.updatedAt = updatedAt
        self.deletedAt = deletedAt
    }

    private enum CodingKeys: String, CodingKey {
        case id, slug, name, enabled, trigger, schedule, app, prompt, placeholders
        case model, taskModel, nextRunAt, lastRun, openRun, createdAt, updatedAt, deletedAt
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(Int64.self, forKey: .id)
        slug = try c.decode(String.self, forKey: .slug)
        name = try c.decode(String.self, forKey: .name)
        enabled = try c.decodeIfPresent(Bool.self, forKey: .enabled) ?? true
        trigger = try c.decode(LoopTrigger.self, forKey: .trigger)
        schedule = try c.decodeIfPresent(LoopSchedule.self, forKey: .schedule)
        app = try c.decode(String.self, forKey: .app)
        prompt = try c.decode(String.self, forKey: .prompt)
        placeholders = try c.decodeIfPresent([String].self, forKey: .placeholders) ?? []
        model = try c.decodeIfPresent(String.self, forKey: .model) ?? ""
        taskModel = try c.decodeIfPresent(String.self, forKey: .taskModel) ?? ""
        nextRunAt = try c.decodeIfPresent(Date.self, forKey: .nextRunAt)
        lastRun = try c.decodeIfPresent(LoopRunBrief.self, forKey: .lastRun)
        openRun = try c.decodeIfPresent(LoopRunBrief.self, forKey: .openRun)
        createdAt = try c.decode(Date.self, forKey: .createdAt)
        updatedAt = try c.decode(Date.self, forKey: .updatedAt)
        deletedAt = try c.decodeIfPresent(Date.self, forKey: .deletedAt)
    }
}

/// A task created by a loop run via `add_loop_task`, with live task statuses (`model.LoopRunTask`).
public struct LoopRunTask: Codable, Identifiable, Hashable, Sendable {
    public var id: Int64
    public var taskId: Int64
    public var deployTaskId: Int64?
    public var app: String
    public var title: String
    public var subject: String
    public var fingerprint: String
    public var taskStatus: String
    public var deployStatus: String?
    public var createdAt: Date

    public init(
        id: Int64,
        taskId: Int64,
        deployTaskId: Int64? = nil,
        app: String,
        title: String,
        subject: String,
        fingerprint: String,
        taskStatus: String,
        deployStatus: String? = nil,
        createdAt: Date = .now
    ) {
        self.id = id
        self.taskId = taskId
        self.deployTaskId = deployTaskId
        self.app = app
        self.title = title
        self.subject = subject
        self.fingerprint = fingerprint
        self.taskStatus = taskStatus
        self.deployStatus = deployStatus
        self.createdAt = createdAt
    }
}

/// An `add_loop_task` call that returned `already_tried`, offered with "Create anyway" (`model.LoopSkippedTask`).
public struct LoopSkippedTask: Codable, Identifiable, Hashable, Sendable {
    public var id: Int64
    public var app: String
    public var title: String
    public var subject: String
    public var fingerprint: String
    public var priorTaskId: Int64?
    public var needsApproval: Bool
    public var approvalReason: String
    public var createdAt: Date

    public init(
        id: Int64,
        app: String,
        title: String,
        subject: String,
        fingerprint: String,
        priorTaskId: Int64? = nil,
        needsApproval: Bool = false,
        approvalReason: String = "",
        createdAt: Date = .now
    ) {
        self.id = id
        self.app = app
        self.title = title
        self.subject = subject
        self.fingerprint = fingerprint
        self.priorTaskId = priorTaskId
        self.needsApproval = needsApproval
        self.approvalReason = approvalReason
        self.createdAt = createdAt
    }

    private enum CodingKeys: String, CodingKey {
        case id, app, title, subject, fingerprint, priorTaskId, needsApproval, approvalReason, createdAt
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(Int64.self, forKey: .id)
        app = try c.decode(String.self, forKey: .app)
        title = try c.decodeIfPresent(String.self, forKey: .title) ?? ""
        subject = try c.decode(String.self, forKey: .subject)
        fingerprint = try c.decode(String.self, forKey: .fingerprint)
        priorTaskId = try c.decodeIfPresent(Int64.self, forKey: .priorTaskId)
        needsApproval = try c.decodeIfPresent(Bool.self, forKey: .needsApproval) ?? false
        approvalReason = try c.decodeIfPresent(String.self, forKey: .approvalReason) ?? ""
        createdAt = try c.decode(Date.self, forKey: .createdAt)
    }
}

/// One firing record of a loop (`model.LoopRun`).
public struct LoopRun: Codable, Identifiable, Hashable, Sendable {
    public var id: Int64
    public var loopId: Int64
    public var cause: String
    public var scheduledAt: Date?
    public var eventKey: String
    public var subject: String
    public var vars: [String: String]
    public var occurredAt: Date?
    public var status: String
    public var reason: String
    public var taskId: Int64?
    public var taskStatus: String?
    public var taskSummary: String
    public var taskError: String
    public var tasks: [LoopRunTask]
    public var skippedTasks: [LoopSkippedTask]
    public var createdAt: Date
    public var startedAt: Date?

    public init(
        id: Int64,
        loopId: Int64,
        cause: String = "schedule",
        scheduledAt: Date? = nil,
        eventKey: String = "",
        subject: String = "",
        vars: [String: String] = [:],
        occurredAt: Date? = nil,
        status: String,
        reason: String = "",
        taskId: Int64? = nil,
        taskStatus: String? = nil,
        taskSummary: String = "",
        taskError: String = "",
        tasks: [LoopRunTask] = [],
        skippedTasks: [LoopSkippedTask] = [],
        createdAt: Date = .now,
        startedAt: Date? = nil
    ) {
        self.id = id
        self.loopId = loopId
        self.cause = cause
        self.scheduledAt = scheduledAt
        self.eventKey = eventKey
        self.subject = subject
        self.vars = vars
        self.occurredAt = occurredAt
        self.status = status
        self.reason = reason
        self.taskId = taskId
        self.taskStatus = taskStatus
        self.taskSummary = taskSummary
        self.taskError = taskError
        self.tasks = tasks
        self.skippedTasks = skippedTasks
        self.createdAt = createdAt
        self.startedAt = startedAt
    }

    private enum CodingKeys: String, CodingKey {
        case id, loopId, cause, scheduledAt, eventKey, subject, vars, occurredAt
        case status, reason, taskId, taskStatus, taskSummary, taskError
        case tasks, skippedTasks, createdAt, startedAt
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(Int64.self, forKey: .id)
        loopId = try c.decode(Int64.self, forKey: .loopId)
        cause = try c.decodeIfPresent(String.self, forKey: .cause) ?? ""
        scheduledAt = try c.decodeIfPresent(Date.self, forKey: .scheduledAt)
        eventKey = try c.decodeIfPresent(String.self, forKey: .eventKey) ?? ""
        subject = try c.decodeIfPresent(String.self, forKey: .subject) ?? ""
        vars = try c.decodeIfPresent([String: String].self, forKey: .vars) ?? [:]
        occurredAt = try c.decodeIfPresent(Date.self, forKey: .occurredAt)
        status = try c.decode(String.self, forKey: .status)
        reason = try c.decodeIfPresent(String.self, forKey: .reason) ?? ""
        taskId = try c.decodeIfPresent(Int64.self, forKey: .taskId)
        taskStatus = try c.decodeIfPresent(String.self, forKey: .taskStatus)
        taskSummary = try c.decodeIfPresent(String.self, forKey: .taskSummary) ?? ""
        taskError = try c.decodeIfPresent(String.self, forKey: .taskError) ?? ""
        tasks = try c.decodeIfPresent([LoopRunTask].self, forKey: .tasks) ?? []
        skippedTasks = try c.decodeIfPresent([LoopSkippedTask].self, forKey: .skippedTasks) ?? []
        createdAt = try c.decode(Date.self, forKey: .createdAt)
        startedAt = try c.decodeIfPresent(Date.self, forKey: .startedAt)
    }
}

/// Response of `GET /api/loops/{slug}` (`model.LoopDetail`: embedded `Loop` fields plus `runs`).
public struct LoopDetail: Codable, Hashable, Sendable {
    public var loop: ClaudioLoop
    public var runs: [LoopRun]

    private enum CodingKeys: String, CodingKey {
        case runs
    }

    public init(loop: ClaudioLoop, runs: [LoopRun] = []) {
        self.loop = loop
        self.runs = runs
    }

    public init(from decoder: Decoder) throws {
        loop = try ClaudioLoop(from: decoder)
        let c = try decoder.container(keyedBy: CodingKeys.self)
        runs = try c.decodeIfPresent([LoopRun].self, forKey: .runs) ?? []
    }

    public func encode(to encoder: Encoder) throws {
        try loop.encode(to: encoder)
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encode(runs, forKey: .runs)
    }
}

/// Body of `POST /api/loops`.
public struct CreateLoopRequest: Codable, Equatable, Sendable {
    public var name: String
    public var slug: String?
    public var enabled: Bool?
    public var trigger: LoopTrigger
    public var schedule: LoopSchedule?
    public var app: String
    public var prompt: String
    public var model: String?
    public var taskModel: String?

    public init(
        name: String,
        slug: String? = nil,
        enabled: Bool? = true,
        trigger: LoopTrigger,
        schedule: LoopSchedule? = nil,
        app: String,
        prompt: String,
        model: String? = nil,
        taskModel: String? = nil
    ) {
        self.name = name
        self.slug = slug
        self.enabled = enabled
        self.trigger = trigger
        self.schedule = schedule
        self.app = app
        self.prompt = prompt
        self.model = model
        self.taskModel = taskModel
    }
}

/// Body of `PATCH /api/loops/{slug}`. Slug is immutable and never sent.
public struct UpdateLoopRequest: Codable, Equatable, Sendable {
    public var name: String?
    public var enabled: Bool?
    public var trigger: LoopTrigger?
    public var schedule: LoopSchedule?
    public var app: String?
    public var prompt: String?
    public var model: String?
    public var taskModel: String?

    public init(
        name: String? = nil,
        enabled: Bool? = nil,
        trigger: LoopTrigger? = nil,
        schedule: LoopSchedule? = nil,
        app: String? = nil,
        prompt: String? = nil,
        model: String? = nil,
        taskModel: String? = nil
    ) {
        self.name = name
        self.enabled = enabled
        self.trigger = trigger
        self.schedule = schedule
        self.app = app
        self.prompt = prompt
        self.model = model
        self.taskModel = taskModel
    }
}

/// Optional body of `POST /api/loops/{slug}/run`.
public struct RunLoopRequest: Codable, Equatable, Sendable {
    public var vars: [String: String]?
    public var subject: String?

    public init(vars: [String: String]? = nil, subject: String? = nil) {
        self.vars = vars
        self.subject = subject
    }
}

/// 200 response of `POST /api/loops/{slug}/run`.
public struct RunLoopResponse: Codable, Hashable, Sendable {
    public var run: LoopRun
    public var task: ClaudioTask

    public init(run: LoopRun, task: ClaudioTask) {
        self.run = run
        self.task = task
    }
}

/// 409 response of `POST /api/loops/{slug}/run` when a run is already open.
public struct LoopOpenConflict: Codable, Equatable, Sendable {
    public var error: String
    public var openRunId: Int64
    public var openTaskId: Int64?

    public init(error: String, openRunId: Int64, openTaskId: Int64? = nil) {
        self.error = error
        self.openRunId = openRunId
        self.openTaskId = openTaskId
    }
}

/// 200 response of `POST /api/loops/{slug}/tasks/{id}/create-anyway`.
public struct AddLoopTaskResponse: Codable, Equatable, Sendable {
    public var result: String
    public var taskId: Int64?
    public var deployTaskId: Int64?
    public var projectId: Int64?
    public var message: String?

    public init(
        result: String,
        taskId: Int64? = nil,
        deployTaskId: Int64? = nil,
        projectId: Int64? = nil,
        message: String? = nil
    ) {
        self.result = result
        self.taskId = taskId
        self.deployTaskId = deployTaskId
        self.projectId = projectId
        self.message = message
    }
}

/// Destinations on the iOS Loops tab's navigation stack.
public enum LoopsRoute: Hashable, Sendable {
    case loop(String)
    case task(Int64)
    case appGraph(String)

    /// The path after opening `app`'s dependency graph: replaces a graph already on top of the
    /// stack instead of stacking a second graph on top of it.
    public static func path(_ path: [LoopsRoute], openingGraph app: String) -> [LoopsRoute] {
        if case .appGraph = path.last {
            var updated = path
            updated[updated.count - 1] = .appGraph(app)
            return updated
        }
        return path + [.appGraph(app)]
    }
}
