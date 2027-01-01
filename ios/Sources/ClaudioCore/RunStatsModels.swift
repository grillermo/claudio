import Foundation

/// Run statistics as claudio-server returns them (internal/model/runs.go). Keys are snake_case
/// on the wire; `JSON.decoder` converts them. Only the Statistics screen reads these; the
/// Task JSON carries none of it (spec decision D9).

/// Common usage totals carried by every statistics row (tokens, dollars, weekly-limit share).
public protocol StatsUsage {
    var totalTokens: Int64 { get }
    /// nil = unknown.
    var costUsd: Double? { get }
    /// Share of the combined weekly limit; `0.5` is `0.5 %`. nil = unknown or unmeasured.
    var weeklyPct: Double? { get }
}

/// The tokens of one model inside one run (a session mixes the main model, subagents, side calls).
public struct RunUsage: Codable, Hashable, Sendable, Identifiable, StatsUsage {
    public var model: String
    public var inputTokens: Int64
    public var outputTokens: Int64
    public var cacheReadTokens: Int64
    public var cacheWriteTokens: Int64
    public var apiCalls: Int
    public var peakContextTokens: Int64
    /// nil = unknown.
    public var costUsd: Double?
    /// nil = unknown or unmeasured weekly limit.
    public var weeklyPct: Double?

    public var id: String { model }
    public var totalTokens: Int64 { inputTokens + outputTokens + cacheReadTokens + cacheWriteTokens }

    public init(model: String, inputTokens: Int64 = 0, outputTokens: Int64 = 0, cacheReadTokens: Int64 = 0,
                cacheWriteTokens: Int64 = 0, apiCalls: Int = 0, peakContextTokens: Int64 = 0, costUsd: Double? = nil,
                weeklyPct: Double? = nil) {
        self.model = model
        self.inputTokens = inputTokens
        self.outputTokens = outputTokens
        self.cacheReadTokens = cacheReadTokens
        self.cacheWriteTokens = cacheWriteTokens
        self.apiCalls = apiCalls
        self.peakContextTokens = peakContextTokens
        self.costUsd = costUsd
        self.weeklyPct = weeklyPct
    }
}

/// One agent session of a task (`GET /api/tasks/{id}/runs`).
public struct TaskRun: Codable, Hashable, Sendable, Identifiable, StatsUsage {
    public var id: Int64
    public var taskId: Int64
    public var attempt: Int
    /// "claude" or "agy".
    public var agent: String
    public var source: String
    public var sourceRef: String
    public var modelRequested: String
    public var effortRequested: String
    public var model: String
    public var effort: String
    public var inputTokens: Int64
    public var outputTokens: Int64
    public var thinkingTokens: Int64
    public var cacheReadTokens: Int64
    public var cacheWriteTokens: Int64
    public var apiCalls: Int
    public var subagents: Int
    public var peakContextTokens: Int64
    /// 0 = unknown.
    public var contextWindow: Int64
    /// nil = unknown (agy writes none).
    public var costUsd: Double?
    /// nil = unknown or unmeasured weekly limit.
    public var weeklyPct: Double?
    public var costSource: String
    public var apiDurationMs: Int64?
    public var startedAt: Date
    public var endedAt: Date
    /// False when the session had not ended when it was read (numbers are partial).
    public var complete: Bool
    public var collectedAt: Date
    private var usageOrNil: [RunUsage]?

    public var usage: [RunUsage] { usageOrNil ?? [] }
    public var totalTokens: Int64 { inputTokens + outputTokens + cacheReadTokens + cacheWriteTokens }
    /// Seconds from the first to the last event.
    public var duration: TimeInterval { endedAt.timeIntervalSince(startedAt) }
    /// agy numbers come from an undocumented format and are labelled best-effort.
    public var isBestEffort: Bool { agent == "agy" }

    private enum CodingKeys: String, CodingKey {
        case id, taskId, attempt, agent, source, sourceRef, modelRequested, effortRequested, model, effort
        case inputTokens, outputTokens, thinkingTokens, cacheReadTokens, cacheWriteTokens
        case apiCalls, subagents, peakContextTokens, contextWindow, costUsd, weeklyPct, costSource, apiDurationMs
        case startedAt, endedAt, complete, collectedAt
        case usageOrNil = "usage"
    }

    public init(id: Int64 = 0, taskId: Int64 = 0, attempt: Int = 1, agent: String = "claude", source: String = "",
                sourceRef: String = "", modelRequested: String = "", effortRequested: String = "",
                model: String = "", effort: String = "", inputTokens: Int64 = 0, outputTokens: Int64 = 0,
                thinkingTokens: Int64 = 0, cacheReadTokens: Int64 = 0, cacheWriteTokens: Int64 = 0,
                apiCalls: Int = 0, subagents: Int = 0, peakContextTokens: Int64 = 0, contextWindow: Int64 = 0,
                costUsd: Double? = nil, weeklyPct: Double? = nil, costSource: String = "",
                apiDurationMs: Int64? = nil, startedAt: Date = Date(timeIntervalSince1970: 0),
                endedAt: Date = Date(timeIntervalSince1970: 0), complete: Bool = true,
                collectedAt: Date = Date(timeIntervalSince1970: 0), usage: [RunUsage] = []) {
        self.id = id
        self.taskId = taskId
        self.attempt = attempt
        self.agent = agent
        self.source = source
        self.sourceRef = sourceRef
        self.modelRequested = modelRequested
        self.effortRequested = effortRequested
        self.model = model
        self.effort = effort
        self.inputTokens = inputTokens
        self.outputTokens = outputTokens
        self.thinkingTokens = thinkingTokens
        self.cacheReadTokens = cacheReadTokens
        self.cacheWriteTokens = cacheWriteTokens
        self.apiCalls = apiCalls
        self.subagents = subagents
        self.peakContextTokens = peakContextTokens
        self.contextWindow = contextWindow
        self.costUsd = costUsd
        self.weeklyPct = weeklyPct
        self.costSource = costSource
        self.apiDurationMs = apiDurationMs
        self.startedAt = startedAt
        self.endedAt = endedAt
        self.complete = complete
        self.collectedAt = collectedAt
        self.usageOrNil = usage
    }
}

/// The compact summary of a task's runs, returned by the stats routes only.
public struct RunStats: Codable, Hashable, Sendable, StatsUsage {
    public var agent: String
    public var model: String
    public var effort: String
    public var totalTokens: Int64
    public var outputTokens: Int64
    public var peakContextTokens: Int64
    /// 0 = unknown.
    public var contextWindow: Int64
    public var costUsd: Double?
    /// Share of the combined weekly limit (`0.5` = `0.5 %`); nil when unknown or unmeasured.
    public var weeklyPct: Double?
    public var durationMs: Int64
    public var runs: Int

    public init(agent: String = "", model: String = "", effort: String = "", totalTokens: Int64 = 0,
                outputTokens: Int64 = 0, peakContextTokens: Int64 = 0, contextWindow: Int64 = 0,
                costUsd: Double? = nil, weeklyPct: Double? = nil, durationMs: Int64 = 0, runs: Int = 1) {
        self.agent = agent
        self.model = model
        self.effort = effort
        self.totalTokens = totalTokens
        self.outputTokens = outputTokens
        self.peakContextTokens = peakContextTokens
        self.contextWindow = contextWindow
        self.costUsd = costUsd
        self.weeklyPct = weeklyPct
        self.durationMs = durationMs
        self.runs = runs
    }
}

/// One row of `GET /api/stats` (key set), or its totals (key nil).
public struct StatsGroup: Codable, Hashable, Sendable, Identifiable, StatsUsage {
    public var key: String?
    public var tasks: Int
    public var inputTokens: Int64
    public var outputTokens: Int64
    public var cacheReadTokens: Int64
    public var cacheWriteTokens: Int64
    public var costUsd: Double?
    /// Share of the combined weekly limit (`0.5` = `0.5 %`); nil when unknown or unmeasured.
    public var weeklyPct: Double?
    /// Number of tasks in this group missing a weekly-limit percentage; nil on older servers.
    public var tasksWithoutPct: Int?
    public var medianPeakContext: Int64
    public var maxPeakContext: Int64

    public var id: String { key ?? "totals" }
    public var totalTokens: Int64 { inputTokens + outputTokens + cacheReadTokens + cacheWriteTokens }

    public static let empty = StatsGroup()

    public init(key: String? = nil, tasks: Int = 0, inputTokens: Int64 = 0, outputTokens: Int64 = 0,
                cacheReadTokens: Int64 = 0, cacheWriteTokens: Int64 = 0, costUsd: Double? = nil,
                weeklyPct: Double? = nil, tasksWithoutPct: Int? = nil,
                medianPeakContext: Int64 = 0, maxPeakContext: Int64 = 0) {
        self.key = key
        self.tasks = tasks
        self.inputTokens = inputTokens
        self.outputTokens = outputTokens
        self.cacheReadTokens = cacheReadTokens
        self.cacheWriteTokens = cacheWriteTokens
        self.costUsd = costUsd
        self.weeklyPct = weeklyPct
        self.tasksWithoutPct = tasksWithoutPct
        self.medianPeakContext = medianPeakContext
        self.maxPeakContext = maxPeakContext
    }
}

/// The body of `GET /api/stats`.
public struct StatsResponse: Codable, Hashable, Sendable {
    public var totals: StatsGroup
    public var groups: [StatsGroup]
    /// Accounts contributing to 100 % and whether the weekly limit is measured; nil on older servers.
    public var weeklyLimit: WeeklyLimitStatus?

    public init(totals: StatsGroup = .empty, groups: [StatsGroup] = [], weeklyLimit: WeeklyLimitStatus? = nil) {
        self.totals = totals
        self.groups = groups
        self.weeklyLimit = weeklyLimit
    }
}

/// The part of a task the stats lists show.
public struct StatsTaskRef: Codable, Hashable, Sendable, Identifiable {
    public var id: Int64
    public var title: String
    public var app: String
    public var projectTitle: String?
    /// The task's display status when the server sends it (nil on older servers).
    public var status: String?

    /// Non-nil when the task is not done (e.g. "running", "needs_review", "cancelled"), so stats
    /// lists can show a status badge only for unfinished tasks.
    public var unfinishedStatus: String? {
        guard let status, !status.isEmpty, status != "done" else { return nil }
        return status
    }

    public init(id: Int64, title: String, app: String, projectTitle: String? = nil, status: String? = nil) {
        self.id = id
        self.title = title
        self.app = app
        self.projectTitle = projectTitle
        self.status = status
    }
}

/// One row of `GET /api/stats/top`.
public struct TopTask: Codable, Hashable, Sendable, Identifiable {
    public var task: StatsTaskRef
    public var runStats: RunStats

    public var id: Int64 { task.id }

    public init(task: StatsTaskRef, runStats: RunStats) {
        self.task = task
        self.runStats = runStats
    }
}

/// One row of `GET /api/stats/tasks`.
public struct StatsTask: Codable, Hashable, Sendable, Identifiable {
    public var task: StatsTaskRef
    public var runStats: RunStats
    public var completedAt: Date?

    public var id: Int64 { task.id }

    public init(task: StatsTaskRef, runStats: RunStats, completedAt: Date? = nil) {
        self.task = task
        self.runStats = runStats
        self.completedAt = completedAt
    }
}

/// The body of `GET /api/stats/tasks`; `total` counts every match, not only this page.
public struct StatsTasksPage: Codable, Hashable, Sendable {
    public var tasks: [StatsTask]
    public var total: Int

    public init(tasks: [StatsTask] = [], total: Int = 0) {
        self.tasks = tasks
        self.total = total
    }
}
