import Foundation
import Testing
import ClaudioCore

private let now = ISO8601DateFormatter().date(from: "2026-12-23T12:00:00Z")!

@Test func statsRangeFromIsAUTCDayAndOpenForAll() {
    #expect(StatsRange.week.from(now: now) == "2026-12-16")
    #expect(StatsRange.month.from(now: now) == "2026-11-23")
    #expect(StatsRange.all.from(now: now) == nil)
}

@Test func statsDayRoundTripsAKey() throws {
    let date = try #require(StatsDay.date(from: "2026-12-22"))
    #expect(StatsDay.string(from: date) == "2026-12-22")
    #expect(StatsDay.date(from: "claude") == nil)
    #expect(StatsDay.date(from: "2026-13-40") == nil)
}

@Test func statsHourRangesStartAtAnExactUTCTime() {
    let late = ISO8601DateFormatter().date(from: "2026-12-24T03:04:05Z")!
    #expect(StatsRange.sixHours.from(now: late) == "2026-12-23T21:04:05Z")
    #expect(StatsRange.eightHours.from(now: late) == "2026-12-23T19:04:05Z")
}

@Test func statsRangeOrderTitlesAndDefault() {
    #expect(StatsRange.allCases.map(\.title) == ["6 h", "8 h", "7 d", "30 d", "All"])
    #expect(StatsFilters().range == .week)
}

@Test func statsHourRoundTripsAKey() throws {
    let date = try #require(StatsInstant.date(from: "2026-12-24T06:00:00Z"))
    #expect(date == ISO8601DateFormatter().date(from: "2026-12-24T06:00:00Z"))
    #expect(StatsInstant.string(from: date) == "2026-12-24T06:00:00Z")
    #expect(StatsInstant.date(from: "2026-12-24") == nil)
    #expect(StatsInstant.date(from: "2026-12-24T25:00:00Z") == nil)
    #expect(StatsInstant.date(from: "claude") == nil)
}

@Test func statsHourRangesChartByHour() {
    for range in [StatsRange.sixHours, .eightHours] {
        #expect(range.chartGroupBy == .hour)
        #expect(range.chartUnit == .hour)
        #expect(range.chartUnitName == "hour")
    }
    #expect(StatsRange.week.chartUnitName == "day")
    #expect(StatsRange.month.chartUnitName == "day")
    #expect(StatsRange.all.chartUnitName == "week")
}

@Test func statsHourRangesPlotWholeHoursAroundTheWindow() throws {
    let at = { (s: String) in ISO8601DateFormatter().date(from: s)! }
    let domain = try #require(StatsRange.sixHours.chartDomain(now: at("2026-12-24T12:34:56Z")))
    #expect(domain.lowerBound == at("2026-12-24T06:00:00Z"))
    #expect(domain.upperBound == at("2026-12-24T13:00:00Z"))
    #expect(StatsRange.week.chartDomain(now: now) == nil)
    #expect(StatsRange.all.chartDomain(now: now) == nil)
}

@Test func statsRangeChartsByDayUnlessAll() {
    #expect(StatsRange.week.chartGroupBy == .day)
    #expect(StatsRange.month.chartGroupBy == .day)
    #expect(StatsRange.all.chartGroupBy == .week)
}

@Test func statsFiltersQueryItemsSkipUnsetFields() {
    var f = StatsFilters()
    #expect(f.queryItems(now: now).map(\.name) == ["from"])
    f.range = .all
    #expect(f.queryItems(now: now).isEmpty)
    f.app = "claudio"
    f.projectID = 3
    f.agent = "agy"
    f.model = "gemini-4-neon"
    #expect(f.queryItems(now: now).map { "\($0.name)=\($0.value ?? "")" }
            == ["app=claudio", "project_id=3", "agent=agy", "model=gemini-4-neon"])
}

@Test func statsFiltersChangingTheAppDropsTheProject() {
    var f = StatsFilters()
    f.selectApp("claudio")
    f.projectID = 3
    f.selectApp("claudio")
    #expect(f.projectID == 3)
    f.selectApp("daisolar")
    #expect(f.projectID == nil)
    #expect(f.app == "daisolar")
    f.selectApp(nil)
    #expect(f.app == nil)
}

@Test func statsFiltersHasFiltersIgnoresTheRange() {
    var f = StatsFilters(range: .all)
    #expect(!f.hasFilters)
    f.agent = "claude"
    #expect(f.hasFilters)
    #expect(f.cleared().hasFilters == false)
    #expect(f.cleared().range == .all)
}

@Test func statsLoopFilterRoundTripsItsQueryValue() {
    for filter in [StatsLoopFilter.anyLoop, .noLoop, .loop(7)] {
        #expect(StatsLoopFilter(queryValue: filter.queryValue) == filter)
    }
    #expect(StatsLoopFilter(queryValue: "app-updates") == nil)
}

@Test func statsFiltersSendAndClearTheLoop() {
    var f = StatsFilters(range: .all, model: "m")
    f.loop = .noLoop
    #expect(f.queryItems(now: now).map { "\($0.name)=\($0.value ?? "")" } == ["model=m", "loop=none"])
    f.model = nil
    #expect(f.hasFilters)
    #expect(f.cleared().loop == nil)
}

@Test func statsFiltersForLoopKeepsTheOtherFilters() {
    let f = StatsFilters(range: .month, app: "readitsoon", agent: "claude", loop: .anyLoop).forLoop(3)
    #expect(f == StatsFilters(range: .month, app: "readitsoon", agent: "claude", loop: .loop(3)))
}
