import Foundation

/// UTC calendar days, the keys `GET /api/stats` uses for `group_by=day|week` and accepts as
/// `from`/`to` ("2026-12-22").
public enum StatsDay {
    private static var utc: Calendar {
        var c = Calendar(identifier: .gregorian)
        c.timeZone = TimeZone(identifier: "UTC") ?? .gmt
        return c
    }

    public static func string(from date: Date) -> String {
        let p = utc.dateComponents([.year, .month, .day], from: date)
        return String(format: "%04d-%02d-%02d", p.year ?? 1970, p.month ?? 1, p.day ?? 1)
    }

    /// The UTC midnight of a "YYYY-MM-DD" key; nil for anything else (a model or agent key).
    public static func date(from key: String) -> Date? {
        let parts = key.split(separator: "-").compactMap { Int($0) }
        guard parts.count == 3, key.count == 10 else { return nil }
        let comps = DateComponents(year: parts[0], month: parts[1], day: parts[2])
        guard let date = utc.date(from: comps), string(from: date) == key else { return nil }
        return date
    }
}

/// UTC times to the second in RFC 3339 form ("2026-12-24T06:00:00Z"): the keys `GET /api/stats`
/// uses for `group_by=hour`, and an exact `from`/`to`.
public enum StatsInstant {
    public static func string(from date: Date) -> String {
        date.formatted(.iso8601)
    }

    /// Nil for anything but the exact form `string(from:)` writes (a day, model or agent key).
    public static func date(from key: String) -> Date? {
        guard let date = try? Date(key, strategy: .iso8601), string(from: date) == key else { return nil }
        return date
    }
}

/// The range picker of the Statistics screen.
public enum StatsRange: String, CaseIterable, Hashable, Sendable {
    case sixHours, eightHours, week, month, all

    /// How far back a range reaches: exact hours, or whole UTC days.
    private enum Span {
        case hours(Int), days(Int), open
    }

    private var span: Span {
        switch self {
        case .sixHours: .hours(6)
        case .eightHours: .hours(8)
        case .week: .days(7)
        case .month: .days(30)
        case .all: .open
        }
    }

    public var title: String {
        switch span {
        case .hours(let n): "\(n) h"
        case .days(let n): "\(n) d"
        case .open: "All"
        }
    }

    /// "Last 7 days", under a loop's title.
    public var longTitle: String {
        switch span {
        case .hours(let n): "Last \(n) hours"
        case .days(let n): "Last \(n) days"
        case .open: "All time"
        }
    }

    /// The `from` value: the exact UTC time that many hours before `now`, or the UTC day that many
    /// days before it; nil for All.
    public func from(now: Date) -> String? {
        switch span {
        case .hours(let n): StatsInstant.string(from: now.addingTimeInterval(-Double(n) * 3600))
        case .days(let n): StatsDay.string(from: now.addingTimeInterval(-Double(n) * 86_400))
        case .open: nil
        }
    }

    /// The per-model series behind the chart: hours, days, or weeks when the range is All.
    public var chartGroupBy: StatsGroupBy {
        switch span {
        case .hours: .hour
        case .days: .day
        case .open: .week
        }
    }

    /// The calendar unit one bar spans.
    public var chartUnit: Calendar.Component {
        switch span {
        case .hours: .hour
        case .days: .day
        case .open: .weekOfYear
        }
    }

    /// What one bar spans, for the "Tokens per …" caption.
    public var chartUnitName: String { chartGroupBy.rawValue }

    /// The whole hours an hour range touches, so hours without runs keep their place on the axis;
    /// nil for the other ranges, whose axis fits the data.
    public func chartDomain(now: Date) -> ClosedRange<Date>? {
        guard case .hours(let n) = span else { return nil }
        let hour = 3600.0
        let current = (now.timeIntervalSince1970 / hour).rounded(.down) * hour
        return Date(timeIntervalSince1970: current - Double(n) * hour)...Date(timeIntervalSince1970: current + hour)
    }
}

/// `group_by` of `GET /api/stats`.
public enum StatsGroupBy: String, Hashable, Sendable {
    case hour, day, week, model, agent, app
    case loopPart = "loop_part"
}

/// The Loop chip: work of any loop, work of none, or one loop.
public enum StatsLoopFilter: Hashable, Sendable {
    case anyLoop, noLoop
    case loop(Int64)

    /// The `loop` query value.
    public var queryValue: String {
        switch self {
        case .anyLoop: "any"
        case .noLoop: "none"
        case .loop(let id): String(id)
        }
    }

    public init?(queryValue: String) {
        switch queryValue {
        case "any": self = .anyLoop
        case "none": self = .noLoop
        default:
            guard let id = Int64(queryValue) else { return nil }
            self = .loop(id)
        }
    }
}

/// `metric` of `GET /api/stats/top`.
public enum StatsTopMetric: String, CaseIterable, Hashable, Sendable {
    case weeklyPct = "weekly_pct"
    case cost, tokens, output
    case peakContext = "peak_context"
    case duration

    public var title: String {
        switch self {
        case .weeklyPct: "Weekly limit"
        case .cost: "Cost"
        case .tokens: "Tokens"
        case .output: "Output tokens"
        case .peakContext: "Peak context"
        case .duration: "Duration"
        }
    }

    /// The leaderboard's section title.
    public var leaderboardTitle: String {
        switch self {
        case .weeklyPct: "Most of your weekly limit"
        case .cost: "Most expensive tasks"
        case .tokens: "Most tokens"
        case .output: "Most output tokens"
        case .peakContext: "Largest context"
        case .duration: "Longest tasks"
        }
    }
}

/// What the stacked chart plots per bar.
public enum StatsMetric: String, CaseIterable, Hashable, Sendable {
    case tokens, weeklyLimit, cost

    public var title: String {
        switch self {
        case .tokens: "Tokens"
        case .weeklyLimit: "Weekly limit"
        case .cost: "Cost"
        }
    }

    /// The chart's title: "Weekly limit used per day".
    public func chartTitle(per unitName: String) -> String {
        switch self {
        case .tokens: "Tokens per \(unitName)"
        case .weeklyLimit: "Weekly limit used per \(unitName)"
        case .cost: "API-equivalent cost per \(unitName)"
        }
    }

    /// A value on the chart's vertical axis.
    public func axisLabel(_ value: Double) -> String {
        switch self {
        case .tokens: StatsFormat.tokens(Int64(value))
        case .weeklyLimit: StatsFormat.percent(value)
        case .cost: StatsFormat.cost(value)
        }
    }
}

/// The range and the chips of the Statistics screen: the query every stats request shares.
public struct StatsFilters: Hashable, Sendable {
    public var range: StatsRange
    public var app: String?
    public var projectID: Int64?
    /// "claude" or "agy".
    public var agent: String?
    public var model: String?
    public var loop: StatsLoopFilter?

    /// The agents a chip can pick.
    public static let agents = ["claude", "agy"]

    public init(range: StatsRange = .week, app: String? = nil, projectID: Int64? = nil,
                agent: String? = nil, model: String? = nil, loop: StatsLoopFilter? = nil) {
        self.range = range
        self.app = app
        self.projectID = projectID
        self.agent = agent
        self.model = model
        self.loop = loop
    }

    /// Picking another app drops the project (a project belongs to one app).
    public mutating func selectApp(_ newApp: String?) {
        if newApp != app { projectID = nil }
        app = newApp
    }

    /// True when any chip is set (the range does not count).
    public var hasFilters: Bool { app != nil || projectID != nil || agent != nil || model != nil || loop != nil }

    /// The same range with every chip cleared.
    public func cleared() -> StatsFilters { StatsFilters(range: range) }

    /// The same filters, narrowed to one model.
    public func forModel(_ model: String) -> StatsFilters {
        var copy = self
        copy.model = model
        return copy
    }

    /// The same filters, narrowed to one loop.
    public func forLoop(_ id: Int64) -> StatsFilters {
        var copy = self
        copy.loop = .loop(id)
        return copy
    }

    /// `from`, `app`, `project_id`, `agent`, `model`, `loop` for the ones that are set.
    public func queryItems(now: Date) -> [URLQueryItem] {
        var items: [URLQueryItem] = []
        if let from = range.from(now: now) { items.append(URLQueryItem(name: "from", value: from)) }
        if let app { items.append(URLQueryItem(name: "app", value: app)) }
        if let projectID { items.append(URLQueryItem(name: "project_id", value: String(projectID))) }
        if let agent { items.append(URLQueryItem(name: "agent", value: agent)) }
        if let model { items.append(URLQueryItem(name: "model", value: model)) }
        if let loop { items.append(URLQueryItem(name: "loop", value: loop.queryValue)) }
        return items
    }
}
