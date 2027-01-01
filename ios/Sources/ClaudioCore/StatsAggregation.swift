import Foundation

extension StatsGroup {
    /// What a chart bar plots for this group; nil when it has no percentage, which is not 0 %.
    public func value(for metric: StatsMetric) -> Double? {
        switch metric {
        case .tokens: Double(totalTokens)
        case .weeklyLimit: weeklyPct
        case .cost: costUsd ?? 0
        }
    }

    /// When this group's bar starts; nil when the key is not a UTC day or hour.
    var barStart: Date? { key.flatMap { StatsDay.date(from: $0) ?? StatsInstant.date(from: $0) } }
}

/// The per-day (or per-hour, per-week) rows of one model or one loop, from
/// `GET /api/stats?group_by=day&model=<id>` or `&loop=<id>`.
public struct StatsSeries: Hashable, Sendable {
    /// The model, or the loop's name: what the chart's legend says.
    public var label: String
    public var groups: [StatsGroup]

    public init(label: String, groups: [StatsGroup]) {
        self.label = label
        self.groups = groups
    }
}

/// One bar segment of the stacked chart.
public struct StatsChartPoint: Hashable, Sendable, Identifiable {
    /// When the bar starts: a UTC day, the Monday of a week, or an hour.
    public var day: Date
    public var label: String
    public var value: Double

    public var id: String { "\(label)|\(day.timeIntervalSince1970)" }

    public init(day: Date, label: String, value: Double) {
        self.day = day
        self.label = label
        self.value = value
    }
}

/// One agent's slice of the split bar.
public struct AgentShare: Hashable, Sendable, Identifiable {
    public var agent: String
    public var tasks: Int
    public var tokens: Int64
    /// Of all tokens; 0 when there are none.
    public var fraction: Double

    public var id: String { agent }
    public var name: String { StatsFormat.agentName(agent) }

    public init(agent: String, tasks: Int, tokens: Int64, fraction: Double) {
        self.agent = agent
        self.tasks = tasks
        self.tokens = tokens
        self.fraction = fraction
    }
}

/// One band of the context histogram: peaks in `lower ..< upper`.
public struct ContextBin: Hashable, Sendable, Identifiable {
    public var lower: Int64
    public var upper: Int64
    public var count: Int

    public var id: Int64 { lower }
    /// "50–100k".
    public var label: String { "\(lower / 1000)–\(upper / 1000)k" }

    public init(lower: Int64, upper: Int64, count: Int) {
        self.lower = lower
        self.upper = upper
        self.count = count
    }
}

/// A KPI tile of the Statistics screen.
public struct KPITile: Hashable, Sendable, Identifiable {
    public var id: String
    public var title: String
    public var value: String

    public init(id: String, title: String, value: String) {
        self.id = id
        self.title = title
        self.value = value
    }
}

/// Pure shaping of stats responses into what the Statistics screen draws.
public enum StatsAggregation {
    /// Every series' rows as bar segments, oldest first, labels in name order within a bar.
    /// Rows whose key is not a UTC day or hour, or that have no value for the metric, are skipped.
    public static func stackedPoints(series: [StatsSeries], metric: StatsMetric) -> [StatsChartPoint] {
        var points: [StatsChartPoint] = []
        for s in series {
            for group in s.groups {
                guard let day = group.barStart, let value = group.value(for: metric) else { continue }
                points.append(StatsChartPoint(day: day, label: s.label, value: value))
            }
        }
        return points.sorted { ($0.day, $0.label) < ($1.day, $1.label) }
    }

    /// The start of the oldest bar.
    public static func firstBar(_ series: [StatsSeries]) -> Date? {
        series.flatMap(\.groups).compactMap(\.barStart).min()
    }

    /// The agent groups as shares of all tokens, biggest first.
    public static func agentShares(_ groups: [StatsGroup]) -> [AgentShare] {
        let all = groups.reduce(Int64(0)) { $0 + $1.totalTokens }
        return groups
            .map { g in
                AgentShare(agent: g.key ?? "", tasks: g.tasks, tokens: g.totalTokens,
                           fraction: all > 0 ? Double(g.totalTokens) / Double(all) : 0)
            }
            .sorted { ($1.tokens, $0.agent) < ($0.tokens, $1.agent) }
    }

    /// The model groups for the table: most tokens first, ties by name.
    public static func modelRows(_ groups: [StatsGroup]) -> [StatsGroup] {
        groups.sorted { ($1.totalTokens, $0.key ?? "") < ($0.totalTokens, $1.key ?? "") }
    }

    /// Peaks counted per `band` tokens (50k by default) from 0 up to the largest peak, empty bands
    /// kept. Peaks of 0 or less (unknown) are ignored.
    public static func contextBins(peaks: [Int64], band: Int64 = 50_000) -> [ContextBin] {
        let known = peaks.filter { $0 > 0 }
        guard let top = known.max(), band > 0 else { return [] }
        var counts = [Int](repeating: 0, count: Int(top / band) + 1)
        for peak in known { counts[Int(peak / band)] += 1 }
        return counts.enumerated().map { index, count in
            ContextBin(lower: Int64(index) * band, upper: Int64(index + 1) * band, count: count)
        }
    }

    /// The window as a rule line, only when it falls inside the histogram's range.
    public static func windowRule(window: Int64, bins: [ContextBin]) -> Int64? {
        guard window > 0, let last = bins.last, window <= last.upper else { return nil }
        return window
    }

    /// The most frequent known (non-zero) window; the larger one on a tie; 0 when none is known.
    public static func commonWindow(_ windows: [Int64]) -> Int64 {
        var counts: [Int64: Int] = [:]
        for w in windows where w > 0 { counts[w, default: 0] += 1 }
        return counts.max { ($0.value, $0.key) < ($1.value, $1.key) }?.key ?? 0
    }

    /// Tasks run, output tokens, total tokens, what the unit shows, median peak context.
    public static func kpiTiles(totals: StatsGroup, unit: StatsUnit, weeks: Double? = nil) -> [KPITile] {
        [
            KPITile(id: "tasks", title: "Tasks run", value: String(totals.tasks)),
            KPITile(id: "output", title: "Output tokens", value: StatsFormat.tokens(totals.outputTokens)),
            KPITile(id: "tokens", title: "Total tokens", value: StatsFormat.tokens(totals.totalTokens)),
        ] + unitTiles(totals, unit: unit, weeks: weeks) + [
            KPITile(id: "median", title: "Median peak context", value: StatsFormat.tokens(totals.medianPeakContext)),
        ]
    }

    /// The share of the weekly limit, with the average per week when `weeks` is set; nothing while
    /// it is being measured; the API cost with an older server.
    public static func unitTiles(_ usage: some StatsUsage, unit: StatsUnit, weeks: Double?) -> [KPITile] {
        switch unit {
        case .measuring:
            return []
        case .apiCost:
            return [KPITile(id: "cost", title: "API-equivalent cost", value: StatsFormat.cost(usage.costUsd))]
        case .weeklyLimit:
            var tiles = [KPITile(id: "weekly", title: "Of your weekly limit", value: usage.weeklyPct.map(StatsFormat.percent) ?? "–")]
            if let weeks, let pct = usage.weeklyPct {
                tiles.append(KPITile(id: "weekly_average", title: "Average per week", value: StatsFormat.percent(pct / weeks)))
            }
            return tiles
        }
    }
}
