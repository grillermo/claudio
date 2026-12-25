import Foundation

/// The run-statistics routes of claudio-server (internal/api/stats.go, runs.go).
extension APIRoutes {
    /// GET: the task's `[TaskRun]`, oldest first.
    public static func taskRuns(_ base: URL, id: Int64) -> URL {
        tasks(base).appending(component: String(id)).appending(path: "runs")
    }

    /// GET: `StatsResponse`. `groupBy` nil asks for totals only.
    public static func stats(_ base: URL, filters: StatsFilters, groupBy: StatsGroupBy?, now: Date = Date()) -> URL {
        var items = filters.queryItems(now: now)
        if let groupBy { items.append(URLQueryItem(name: "group_by", value: groupBy.rawValue)) }
        return withQuery(base.appending(path: "api/stats"), items)
    }

    /// GET: the `[TopTask]` leaderboard for a metric.
    public static func statsTop(_ base: URL, filters: StatsFilters, metric: StatsTopMetric, limit: Int, now: Date = Date()) -> URL {
        var items = filters.queryItems(now: now)
        items.append(URLQueryItem(name: "metric", value: metric.rawValue))
        items.append(URLQueryItem(name: "limit", value: String(limit)))
        return withQuery(base.appending(path: "api/stats/top"), items)
    }

    /// GET: a `StatsTasksPage` of tasks, newest first, narrowed by a non-blank `search`.
    /// Without `allStatuses`, only finished tasks are returned; with it, every status counted in
    /// `GET /api/stats` is included (an older server ignores the parameter).
    public static func statsTasks(_ base: URL, filters: StatsFilters, search: String?, limit: Int, offset: Int,
                                  allStatuses: Bool = false, now: Date = Date()) -> URL {
        var items = filters.queryItems(now: now)
        if let q = search?.trimmingCharacters(in: .whitespacesAndNewlines), !q.isEmpty {
            items.append(URLQueryItem(name: "q", value: q))
        }
        if allStatuses {
            items.append(URLQueryItem(name: "all_statuses", value: "1"))
        }
        items.append(URLQueryItem(name: "limit", value: String(limit)))
        items.append(URLQueryItem(name: "offset", value: String(offset)))
        return withQuery(base.appending(path: "api/stats/tasks"), items)
    }

    /// Appends `items` with every character but `A-Za-z0-9-._~` percent-encoded, so `+`, `&`
    /// and spaces in an app name or search text reach a Go server intact.
    static func withQuery(_ url: URL, _ items: [URLQueryItem]) -> URL {
        guard !items.isEmpty, var components = URLComponents(url: url, resolvingAgainstBaseURL: false) else { return url }
        let allowed = CharacterSet(charactersIn: "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-._~")
        components.percentEncodedQuery = items
            .map { item in
                let value = (item.value ?? "").addingPercentEncoding(withAllowedCharacters: allowed) ?? ""
                return "\(item.name)=\(value)"
            }
            .joined(separator: "&")
        return components.url ?? url
    }
}
