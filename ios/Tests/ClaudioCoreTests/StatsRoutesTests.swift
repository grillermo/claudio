import Foundation
import Testing
import ClaudioCore

private let base = URL(string: "http://192.168.1.1:4610")!
private let now = ISO8601DateFormatter().date(from: "2026-12-23T12:00:00Z")!

@Test func statsRunsRoute() {
    #expect(APIRoutes.taskRuns(base, id: 521).absoluteString == "http://192.168.1.1:4610/api/tasks/521/runs")
}

@Test func statsRouteCarriesFiltersThenGroupBy() {
    let f = StatsFilters(range: .week, app: "claudio", projectID: 3, agent: "claude", model: "claude-opus-5-5")
    let url = APIRoutes.stats(base, filters: f, groupBy: .day, now: now)
    #expect(url.absoluteString == "http://192.168.1.1:4610/api/stats?from=2026-12-16&app=claudio&project_id=3&agent=claude&model=claude-opus-5-5&group_by=day")
}

@Test func statsRouteWithoutFiltersHasNoQuery() {
    let url = APIRoutes.stats(base, filters: StatsFilters(range: .all), groupBy: nil, now: now)
    #expect(url.absoluteString == "http://192.168.1.1:4610/api/stats")
}

@Test func statsTopRoute() {
    let url = APIRoutes.statsTop(base, filters: StatsFilters(range: .month), metric: .peakContext, limit: 20, now: now)
    #expect(url.absoluteString == "http://192.168.1.1:4610/api/stats/top?from=2026-11-23&metric=peak_context&limit=20")
}

@Test func statsTasksRouteEncodesTheSearchText() {
    let url = APIRoutes.statsTasks(base, filters: StatsFilters(range: .all, app: "my app"), search: "a b+c&d", limit: 50, offset: 100, now: now)
    #expect(url.absoluteString == "http://192.168.1.1:4610/api/stats/tasks?app=my%20app&q=a%20b%2Bc%26d&limit=50&offset=100")
}

@Test func statsTasksRouteOmitsABlankSearch() {
    let url = APIRoutes.statsTasks(base, filters: StatsFilters(range: .all), search: "  ", limit: 200, offset: 0, now: now)
    #expect(url.absoluteString == "http://192.168.1.1:4610/api/stats/tasks?limit=200&offset=0")
}

@Test func statsRoutesSendTheSameExactFromForAnHourRange() {
    let base = URL(string: "http://h:1")!
    let now = ISO8601DateFormatter().date(from: "2026-12-24T12:34:56Z")!
    let f = StatsFilters(range: .sixHours)
    let from = "from=2026-12-24T06%3A34%3A56Z"
    #expect(APIRoutes.stats(base, filters: f, groupBy: .hour, now: now).absoluteString == "http://h:1/api/stats?\(from)&group_by=hour")
    #expect(APIRoutes.statsTop(base, filters: f, metric: .cost, limit: 5, now: now).absoluteString == "http://h:1/api/stats/top?\(from)&metric=cost&limit=5")
    #expect(APIRoutes.statsTasks(base, filters: f, search: nil, limit: 5, offset: 0, now: now).absoluteString == "http://h:1/api/stats/tasks?\(from)&limit=5&offset=0")
}

@Test func statsTasksRouteIncludesAllStatusesWhenRequested() {
    let f = StatsFilters(range: .sixHours, app: "claudio", projectID: 7, agent: "claude").forModel("claude-opus-5-5")
    let exactNow = ISO8601DateFormatter().date(from: "2026-12-24T12:34:56Z")!
    let url = APIRoutes.statsTasks(base, filters: f, search: nil, limit: 50, offset: 0, allStatuses: true, now: exactNow)
    #expect(url.absoluteString == "http://192.168.1.1:4610/api/stats/tasks?from=2026-12-24T06%3A34%3A56Z&app=claudio&project_id=7&agent=claude&model=claude-opus-5-5&all_statuses=1&limit=50&offset=0")

    // Without allStatuses (default), the parameter is omitted so existing callers stay unchanged.
    let doneOnly = APIRoutes.statsTasks(base, filters: f, search: nil, limit: 50, offset: 0, now: exactNow)
    #expect(!doneOnly.absoluteString.contains("all_statuses"))
}

@Test func statsFiltersForModelKeepsOtherFiltersAndOverridesModel() {
    let base = StatsFilters(range: .eightHours, app: "claudio", projectID: 3, agent: "agy", model: "old-model")
    let narrowed = base.forModel("gemini-4-neon")
    #expect(narrowed.range == .eightHours)
    #expect(narrowed.app == "claudio")
    #expect(narrowed.projectID == 3)
    #expect(narrowed.agent == "agy")
    #expect(narrowed.model == "gemini-4-neon")
}

@Test func statsRoutesCarryTheLoopFilter() {
    let f = StatsFilters(range: .all, loop: .loop(3))
    #expect(APIRoutes.stats(base, filters: f, groupBy: .loopPart, now: now).absoluteString
            == "http://192.168.1.1:4610/api/stats?loop=3&group_by=loop_part")
    #expect(APIRoutes.statsTasks(base, filters: f, search: nil, limit: 5, offset: 0, now: now).absoluteString
            == "http://192.168.1.1:4610/api/stats/tasks?loop=3&limit=5&offset=0")
}

@Test func statsLoopsRoute() {
    let f = StatsFilters(range: .week, app: "readitsoon", loop: .anyLoop)
    #expect(APIRoutes.statsLoops(base, filters: f, now: now).absoluteString
            == "http://192.168.1.1:4610/api/stats/loops?from=2026-12-16&app=readitsoon&loop=any")
}

@Test func statsLoopRunsRouteNamesTheLoopOnlyInThePath() {
    let f = StatsFilters(range: .week, agent: "claude", loop: .loop(3))
    #expect(APIRoutes.statsLoopRuns(base, loopID: 3, filters: f, limit: 50, offset: 100, now: now).absoluteString
            == "http://192.168.1.1:4610/api/stats/loops/3/runs?from=2026-12-16&agent=claude&limit=50&offset=100")
}
