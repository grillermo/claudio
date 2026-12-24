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

/// The range picker of the Statistics screen.
public enum StatsRange: String, CaseIterable, Hashable, Sendable {
    case week, month, all

    public var title: String {
        switch self {
        case .week: "7 d"
        case .month: "30 d"
        case .all: "All"
        }
    }

    public var days: Int? {
        switch self {
        case .week: 7
        case .month: 30
        case .all: nil
        }
    }

    /// The `from` value: the UTC day `days` before `now`; nil for All.
    public func fromDay(now: Date) -> String? {
        guard let days else { return nil }
        return StatsDay.string(from: now.addingTimeInterval(-Double(days) * 86_400))
    }

    /// The per-model series behind the chart: days, or weeks when the range is All.
    public var chartGroupBy: StatsGroupBy { self == .all ? .week : .day }

    /// The calendar unit one bar spans.
    public var chartUnit: Calendar.Component { self == .all ? .weekOfYear : .day }
}

/// `group_by` of `GET /api/stats`.
public enum StatsGroupBy: String, Hashable, Sendable {
    case day, week, model, agent, app
}

/// `metric` of `GET /api/stats/top`.
public enum StatsTopMetric: String, CaseIterable, Hashable, Sendable {
    case cost, tokens, output
    case peakContext = "peak_context"
    case duration

    public var title: String {
        switch self {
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
    case tokens, cost

    public var title: String { self == .tokens ? "Tokens" : "Cost" }
}

/// The range and the chips of the Statistics screen: the query every stats request shares.
public struct StatsFilters: Hashable, Sendable {
    public var range: StatsRange
    public var app: String?
    public var projectID: Int64?
    /// "claude" or "agy".
    public var agent: String?
    public var model: String?

    /// The agents a chip can pick.
    public static let agents = ["claude", "agy"]

    public init(range: StatsRange = .week, app: String? = nil, projectID: Int64? = nil,
                agent: String? = nil, model: String? = nil) {
        self.range = range
        self.app = app
        self.projectID = projectID
        self.agent = agent
        self.model = model
    }

    /// Picking another app drops the project (a project belongs to one app).
    public mutating func selectApp(_ newApp: String?) {
        if newApp != app { projectID = nil }
        app = newApp
    }

    /// True when any chip is set (the range does not count).
    public var hasFilters: Bool { app != nil || projectID != nil || agent != nil || model != nil }

    /// The same range with every chip cleared.
    public func cleared() -> StatsFilters { StatsFilters(range: range) }

    /// `from`, `app`, `project_id`, `agent`, `model` for the ones that are set.
    public func queryItems(now: Date) -> [URLQueryItem] {
        var items: [URLQueryItem] = []
        if let from = range.fromDay(now: now) { items.append(URLQueryItem(name: "from", value: from)) }
        if let app { items.append(URLQueryItem(name: "app", value: app)) }
        if let projectID { items.append(URLQueryItem(name: "project_id", value: String(projectID))) }
        if let agent { items.append(URLQueryItem(name: "agent", value: agent)) }
        if let model { items.append(URLQueryItem(name: "model", value: model)) }
        return items
    }
}
