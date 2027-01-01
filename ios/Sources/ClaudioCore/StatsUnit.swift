import Foundation

/// What Statistics shows beside tokens. The server decides: it knows the weekly limit, is still
/// measuring it, or is an older one that only has API cost.
public enum StatsUnit: Hashable, Sendable {
    case weeklyLimit, measuring, apiCost

    /// `status` is the `weekly_limit` of a stats answer; an older server sends none.
    public init(_ status: WeeklyLimitStatus?) {
        guard let status else { self = .apiCost; return }
        self = status.measured ? .weeklyLimit : .measuring
    }

    /// The number a row ends with. Usage with no percentage shows its tokens, never 0 %.
    public func headline(_ usage: some StatsUsage) -> String {
        switch self {
        case .weeklyLimit: usage.weeklyPct.map(StatsFormat.percent) ?? Self.tokens(usage)
        case .measuring: Self.tokens(usage)
        case .apiCost: StatsFormat.cost(usage.costUsd)
        }
    }

    /// What follows the tokens in a caption; nil while there is nothing to add.
    public func caption(_ usage: some StatsUsage) -> String? {
        switch self {
        case .weeklyLimit: usage.weeklyPct.map(StatsFormat.percent) ?? "no percentage"
        case .measuring: nil
        case .apiCost: StatsFormat.cost(usage.costUsd)
        }
    }

    /// "2 tasks have no percentage"; nil when all have one, or when the screen shows none.
    public func missingNote(_ tasks: Int?) -> String? {
        guard self == .weeklyLimit, let tasks, tasks > 0 else { return nil }
        return tasks == 1 ? "1 task has no percentage" : "\(tasks) tasks have no percentage"
    }

    /// "18.7M tokens".
    public static func tokens(_ usage: some StatsUsage) -> String { "\(StatsFormat.tokens(usage.totalTokens)) tokens" }

    /// What the usage charts can plot. One option needs no switch.
    public var metrics: [StatsMetric] {
        switch self {
        case .weeklyLimit: [.tokens, .weeklyLimit]
        case .measuring: [.tokens]
        case .apiCost: [.tokens, .cost]
        }
    }

    /// What the ranking can sort by, the default first.
    public var topMetrics: [StatsTopMetric] {
        let others: [StatsTopMetric] = [.tokens, .output, .peakContext, .duration]
        return switch self {
        case .weeklyLimit: [.weeklyPct] + others
        case .measuring: others
        case .apiCost: [.cost] + others
        }
    }

    /// The same choice when this unit has it, else what stands in for it.
    public func resolve(_ metric: StatsMetric) -> StatsMetric {
        metrics.contains(metric) ? metric : metrics[metrics.count - 1]
    }

    public func resolve(_ metric: StatsTopMetric) -> StatsTopMetric {
        topMetrics.contains(metric) ? metric : topMetrics[0]
    }

    /// The run page's line about one run.
    public var runLabel: String { self == .apiCost ? "Cost" : "Limit" }

    public func runValue(_ run: some StatsUsage) -> String {
        switch self {
        case .weeklyLimit: run.weeklyPct.map { "\(StatsFormat.percent($0)) of your weekly limit (estimate)" } ?? "no percentage"
        case .measuring: "measuring your weekly limit"
        case .apiCost: run.costUsd == nil ? "cost unknown" : "\(StatsFormat.cost(run.costUsd)) (API-equivalent)"
        }
    }
}

extension WeeklyLimitStatus {
    /// Why there are no percentages yet.
    public var measuringDetail: String {
        accounts.isEmpty
            ? "No Claude account could be read in the last 7 days. Sign in to them again in cswap."
            : "Percentages appear once an account uses 10% more of its week. Until then, Statistics shows tokens."
    }

    /// Who makes up 100 % and when each was read: "one@example.com · read today 9:00".
    public func accountLines(now: Date = .now, calendar: Calendar = .current) -> [String] {
        accounts.map { account in
            let read = LoopDisplay.dateTimeLabel(account.lastReadAt, now: now, calendar: calendar, lowercaseRelativeDay: true)
            return "\(account.account) · read \(read)" + (account.estimated ? " · size estimated" : "")
        }
    }
}

extension StatsRange {
    /// How many weeks the range covers, for the average per week of the ranges where the total can
    /// pass 100 %; nil for 7 days or less. `first` is the oldest usage on screen, which All starts at.
    public func weeks(now: Date, first: Date?) -> Double? {
        switch self {
        case .sixHours, .eightHours, .week: nil
        case .month: 30.0 / 7
        case .all: first.map { max(1, now.timeIntervalSince($0) / (7 * 86_400)) }
        }
    }
}
