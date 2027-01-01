import Foundation

/// The weekly limit and the loop statistics as claudio-server returns them
/// (internal/model/weekly_limits.go and runs.go). Keys are snake_case on the wire.

/// One Claude account that counts toward 100 %.
public struct WeeklyLimitAccount: Codable, Hashable, Sendable, Identifiable {
    public var account: String
    public var lastReadAt: Date
    /// nil until some account has been measured.
    public var weekSize: Double?
    /// True when the size is the average of the other accounts.
    public var estimated: Bool

    public var id: String { account }

    public init(account: String, lastReadAt: Date, weekSize: Double? = nil, estimated: Bool = false) {
        self.account = account
        self.lastReadAt = lastReadAt
        self.weekSize = weekSize
        self.estimated = estimated
    }
}

/// `weekly_limit` of the stats routes: which accounts make up 100 % and whether it is measured yet.
public struct WeeklyLimitStatus: Codable, Hashable, Sendable {
    /// False until the size of a week is known: there are no percentages yet.
    public var measured: Bool
    public var totalWeekSize: Double?
    public var accounts: [WeeklyLimitAccount]

    public init(measured: Bool, totalWeekSize: Double? = nil, accounts: [WeeklyLimitAccount] = []) {
        self.measured = measured
        self.totalWeekSize = totalWeekSize
        self.accounts = accounts
    }
}

/// The totals of all loops in `GET /api/stats/loops`.
public struct StatsLoopTotals: Codable, Hashable, Sendable, StatsUsage {
    public var runs: Int
    public var tasks: Int
    public var tasksWithoutPct: Int
    public var totalTokens: Int64
    public var costUsd: Double?
    public var weeklyPct: Double?

    public static let empty = StatsLoopTotals()

    public init(runs: Int = 0, tasks: Int = 0, tasksWithoutPct: Int = 0, totalTokens: Int64 = 0,
                costUsd: Double? = nil, weeklyPct: Double? = nil) {
        self.runs = runs
        self.tasks = tasks
        self.tasksWithoutPct = tasksWithoutPct
        self.totalTokens = totalTokens
        self.costUsd = costUsd
        self.weeklyPct = weeklyPct
    }
}

/// One loop of `GET /api/stats/loops`.
public struct StatsLoop: Codable, Hashable, Sendable, Identifiable, StatsUsage {
    public var id: Int64
    public var slug: String
    public var name: String
    public var enabled: Bool
    public var deleted: Bool
    public var runs: Int
    public var tasks: Int
    public var tasksWithoutPct: Int
    public var totalTokens: Int64
    public var costUsd: Double?
    public var weeklyPct: Double?

    public var totals: StatsLoopTotals {
        StatsLoopTotals(runs: runs, tasks: tasks, tasksWithoutPct: tasksWithoutPct, totalTokens: totalTokens,
                        costUsd: costUsd, weeklyPct: weeklyPct)
    }

    public init(id: Int64, slug: String, name: String, enabled: Bool = true, deleted: Bool = false, runs: Int = 0,
                tasks: Int = 0, tasksWithoutPct: Int = 0, totalTokens: Int64 = 0, costUsd: Double? = nil,
                weeklyPct: Double? = nil) {
        self.id = id
        self.slug = slug
        self.name = name
        self.enabled = enabled
        self.deleted = deleted
        self.runs = runs
        self.tasks = tasks
        self.tasksWithoutPct = tasksWithoutPct
        self.totalTokens = totalTokens
        self.costUsd = costUsd
        self.weeklyPct = weeklyPct
    }
}

/// The body of `GET /api/stats/loops`. The server sorts `loops`, largest first.
public struct StatsLoopsResponse: Codable, Hashable, Sendable {
    public var totals: StatsLoopTotals
    public var loops: [StatsLoop]
    public var weeklyLimit: WeeklyLimitStatus

    public init(totals: StatsLoopTotals = .empty, loops: [StatsLoop] = [], weeklyLimit: WeeklyLimitStatus) {
        self.totals = totals
        self.loops = loops
        self.weeklyLimit = weeklyLimit
    }
}

/// What a task belongs to inside a loop run, and the keys of `group_by=loop_part`.
public enum StatsLoopPart: String, CaseIterable, Hashable, Sendable {
    case run, created
    case followUp = "follow_up"
    case planning
}

/// The orchestrator passes of one loop run. They are not tasks.
public struct StatsLoopPlanning: Codable, Hashable, Sendable, StatsUsage {
    public var passes: Int
    public var totalTokens: Int64
    public var costUsd: Double?
    public var weeklyPct: Double?

    public init(passes: Int, totalTokens: Int64, costUsd: Double? = nil, weeklyPct: Double? = nil) {
        self.passes = passes
        self.totalTokens = totalTokens
        self.costUsd = costUsd
        self.weeklyPct = weeklyPct
    }
}

/// One task of a loop run, with only the usage that passes the filters.
public struct StatsLoopTask: Codable, Hashable, Sendable, Identifiable, StatsUsage {
    public var task: StatsTaskRef
    /// A `StatsLoopPart` raw value, kept as text so a new part does not break decoding.
    public var loopPart: String
    public var totalTokens: Int64
    public var costUsd: Double?
    public var weeklyPct: Double?

    public var id: Int64 { task.id }

    public init(task: StatsTaskRef, loopPart: String, totalTokens: Int64 = 0, costUsd: Double? = nil,
                weeklyPct: Double? = nil) {
        self.task = task
        self.loopPart = loopPart
        self.totalTokens = totalTokens
        self.costUsd = costUsd
        self.weeklyPct = weeklyPct
    }
}

/// One run of a loop in `GET /api/stats/loops/{id}/runs`.
public struct StatsLoopRun: Codable, Hashable, Sendable, Identifiable, StatsUsage {
    public var id: Int64
    /// "schedule", "event" or "manual".
    public var cause: String
    /// What an event was about, such as a Sentry issue id.
    public var subject: String?
    public var startedAt: Date
    public var tasksCount: Int
    public var tasksWithoutPct: Int
    public var totalTokens: Int64
    public var costUsd: Double?
    public var weeklyPct: Double?
    public var planning: StatsLoopPlanning?
    public var tasks: [StatsLoopTask]

    public init(id: Int64, cause: String, subject: String? = nil, startedAt: Date, tasksCount: Int = 0,
                tasksWithoutPct: Int = 0, totalTokens: Int64 = 0, costUsd: Double? = nil, weeklyPct: Double? = nil,
                planning: StatsLoopPlanning? = nil, tasks: [StatsLoopTask] = []) {
        self.id = id
        self.cause = cause
        self.subject = subject
        self.startedAt = startedAt
        self.tasksCount = tasksCount
        self.tasksWithoutPct = tasksWithoutPct
        self.totalTokens = totalTokens
        self.costUsd = costUsd
        self.weeklyPct = weeklyPct
        self.planning = planning
        self.tasks = tasks
    }
}

/// The body of `GET /api/stats/loops/{id}/runs`, newest run first; `total` counts every run.
public struct StatsLoopRunsPage: Codable, Hashable, Sendable {
    public var total: Int
    public var runs: [StatsLoopRun]
    public var weeklyLimit: WeeklyLimitStatus

    public init(total: Int = 0, runs: [StatsLoopRun] = [], weeklyLimit: WeeklyLimitStatus) {
        self.total = total
        self.runs = runs
        self.weeklyLimit = weeklyLimit
    }
}
