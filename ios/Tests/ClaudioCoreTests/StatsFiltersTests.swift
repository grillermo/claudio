import Foundation
import Testing
import ClaudioCore

private let now = ISO8601DateFormatter().date(from: "2026-12-23T12:00:00Z")!

@Test func statsRangeFromDayIsUTCAndOpenForAll() {
    #expect(StatsRange.week.fromDay(now: now) == "2026-12-16")
    #expect(StatsRange.month.fromDay(now: now) == "2026-11-23")
    #expect(StatsRange.all.fromDay(now: now) == nil)
}

@Test func statsDayRoundTripsAKey() throws {
    let date = try #require(StatsDay.date(from: "2026-12-22"))
    #expect(StatsDay.string(from: date) == "2026-12-22")
    #expect(StatsDay.date(from: "claude") == nil)
    #expect(StatsDay.date(from: "2026-13-40") == nil)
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
