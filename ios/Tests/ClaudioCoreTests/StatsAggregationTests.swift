import Foundation
import Testing
import ClaudioCore

private func day(_ key: String) -> Date { StatsDay.date(from: key)! }

@Test func statsAggStacksOneSeriesPerModelSortedByDayThenModel() {
    let opus = StatsSeries(model: "claude-opus-5-5", groups: [
        StatsGroup(key: "2026-12-21", inputTokens: 10, outputTokens: 20, cacheReadTokens: 30, cacheWriteTokens: 40, costUsd: 2),
    ])
    let sonnet = StatsSeries(model: "claude-sonnet-5-5", groups: [
        StatsGroup(key: "2026-12-22", inputTokens: 5),
        StatsGroup(key: "2026-12-21", inputTokens: 50, costUsd: 1),
        StatsGroup(key: "not-a-day", inputTokens: 999),
    ])
    let tokens = StatsAggregation.stackedPoints(series: [sonnet, opus], metric: .tokens)
    #expect(tokens.map(\.model) == ["claude-opus-5-5", "claude-sonnet-5-5", "claude-sonnet-5-5"])
    #expect(tokens.map(\.value) == [100, 50, 5])
    #expect(tokens.map(\.day) == [day("2026-12-21"), day("2026-12-21"), day("2026-12-22")])
    let cost = StatsAggregation.stackedPoints(series: [sonnet, opus], metric: .cost)
    #expect(cost.map(\.value) == [2, 1, 0])
}

@Test func statsAggStacksHourKeys() {
    let opus = StatsSeries(model: "claude-opus-5-5", groups: [
        StatsGroup(key: "2026-12-24T07:00:00Z", inputTokens: 7),
        StatsGroup(key: "2026-12-24T06:00:00Z", inputTokens: 6),
    ])
    let points = StatsAggregation.stackedPoints(series: [opus], metric: .tokens)
    #expect(points.map(\.value) == [6, 7])
    #expect(points.map(\.day) == [day("2026-12-24").addingTimeInterval(6 * 3600), day("2026-12-24").addingTimeInterval(7 * 3600)])
}

@Test func statsAggAgentSharesSplitByTokens() {
    let groups = [
        StatsGroup(key: "agy", tasks: 2, inputTokens: 100),
        StatsGroup(key: "claude", tasks: 8, inputTokens: 300),
    ]
    let shares = StatsAggregation.agentShares(groups)
    #expect(shares.map(\.agent) == ["claude", "agy"])
    #expect(shares.map(\.name) == ["Claude", "agy"])
    #expect(shares[0].fraction == 0.75)
    #expect(shares[0].tasks == 8)
    #expect(shares[1].tokens == 100)
    #expect(StatsAggregation.agentShares([StatsGroup(key: "claude")]).first?.fraction == 0)
}

@Test func statsAggModelRowsSortByTokensThenKey() {
    let rows = StatsAggregation.modelRows([
        StatsGroup(key: "b", inputTokens: 5), StatsGroup(key: "a", inputTokens: 5), StatsGroup(key: "c", inputTokens: 9),
    ])
    #expect(rows.map(\.key) == ["c", "a", "b"])
}

@Test func statsAggContextBinsCountPeaksPerBand() {
    let bins = StatsAggregation.contextBins(peaks: [34_083, 68_046, 70_000, 139_619, 0])
    #expect(bins.map(\.count) == [1, 2, 1])
    #expect(bins.map(\.lower) == [0, 50_000, 100_000])
    #expect(bins.map(\.upper) == [50_000, 100_000, 150_000])
    #expect(bins.map(\.label) == ["0–50k", "50–100k", "100–150k"])
    #expect(StatsAggregation.contextBins(peaks: [50_000]).map(\.count) == [0, 1])
    #expect(StatsAggregation.contextBins(peaks: [0, -1]).isEmpty)
}

@Test func statsAggContextBinsKeepEmptyBandsBetween() {
    let bins = StatsAggregation.contextBins(peaks: [10_000, 210_000])
    #expect(bins.map(\.count) == [1, 0, 0, 0, 1])
}

@Test func statsAggWindowRuleOnlyWhenInsideTheBins() {
    let bins = StatsAggregation.contextBins(peaks: [34_083, 262_012])
    #expect(StatsAggregation.windowRule(window: 300_000, bins: bins) == 300_000)
    #expect(StatsAggregation.windowRule(window: 1_000_000, bins: bins) == nil)
    #expect(StatsAggregation.windowRule(window: 0, bins: bins) == nil)
    #expect(StatsAggregation.windowRule(window: 100_000, bins: []) == nil)
}

@Test func statsAggCommonWindowIsTheMostFrequentKnownOne() {
    #expect(StatsAggregation.commonWindow([1_000_000, 0, 512_000, 1_000_000]) == 1_000_000)
    #expect(StatsAggregation.commonWindow([512_000, 1_000_000]) == 1_000_000)
    #expect(StatsAggregation.commonWindow([0, 0]) == 0)
    #expect(StatsAggregation.commonWindow([]) == 0)
}

@Test func statsAggKPITilesFormatTheTotals() {
    let totals = StatsGroup(tasks: 12, inputTokens: 10, outputTokens: 3_475_607, cacheReadTokens: 1_000_000,
                            cacheWriteTokens: 0, costUsd: 334.13, medianPeakContext: 68_046, maxPeakContext: 262_012)
    let tiles = StatsAggregation.kpiTiles(totals: totals)
    #expect(tiles.map(\.id) == ["tasks", "output", "tokens", "cost", "median"])
    #expect(tiles.map(\.value) == ["12", "3.48M", "4.48M", "$334.13", "68.0k"])
    #expect(tiles.map(\.title) == ["Tasks run", "Output tokens", "Total tokens", "API-equivalent cost", "Median peak context"])
}
