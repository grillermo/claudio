import Foundation
import Testing
import ClaudioCore

private let priced = RunStats(totalTokens: 18_700_000, costUsd: 64, weeklyPct: 3.2)
private let agy = RunStats(agent: "agy", totalTokens: 2_900_000)

@Test func statsFormatPercent() {
    #expect(StatsFormat.percent(0) == "0%")
    #expect(StatsFormat.percent(0.004) == "<0.01%")
    #expect(StatsFormat.percent(0.01) == "0.01%")
    #expect(StatsFormat.percent(0.45) == "0.45%")
    #expect(StatsFormat.percent(0.996) == "1.0%")
    #expect(StatsFormat.percent(3.71) == "3.7%")
    #expect(StatsFormat.percent(99.96) == "100%")
    #expect(StatsFormat.percent(142.4) == "142%")
}

@Test func statsUnitFollowsTheServer() {
    #expect(StatsUnit(nil) == .apiCost)
    #expect(StatsUnit(WeeklyLimitStatus(measured: false)) == .measuring)
    #expect(StatsUnit(WeeklyLimitStatus(measured: true)) == .weeklyLimit)
}

@Test func statsUnitHeadlineAndCaption() {
    #expect(StatsUnit.weeklyLimit.headline(priced) == "3.2%")
    #expect(StatsUnit.measuring.headline(priced) == "18.7M tokens")
    #expect(StatsUnit.apiCost.headline(priced) == "$64.00")
    #expect(StatsUnit.weeklyLimit.caption(priced) == "3.2%")
    #expect(StatsUnit.measuring.caption(priced) == nil)
    #expect(StatsUnit.apiCost.caption(priced) == "$64.00")
}

@Test func statsUnitNeverShowsMissingPercentagesAsZero() {
    #expect(StatsUnit.weeklyLimit.headline(agy) == "2.90M tokens")
    #expect(StatsUnit.weeklyLimit.caption(agy) == "no percentage")
    #expect(StatsUnit.apiCost.headline(agy) == "–")
}

@Test func statsUnitCountsTasksWithNoPercentage() {
    #expect(StatsUnit.weeklyLimit.missingNote(2) == "2 tasks have no percentage")
    #expect(StatsUnit.weeklyLimit.missingNote(1) == "1 task has no percentage")
    #expect(StatsUnit.weeklyLimit.missingNote(0) == nil)
    #expect(StatsUnit.weeklyLimit.missingNote(nil) == nil)
    #expect(StatsUnit.measuring.missingNote(2) == nil)
    #expect(StatsUnit.apiCost.missingNote(2) == nil)
}

@Test func statsMeasuringDetailSaysWhenNoAccountIsReadable() {
    let account = WeeklyLimitAccount(account: "one@example.com", lastReadAt: Date(timeIntervalSince1970: 0))
    #expect(WeeklyLimitStatus(measured: false, accounts: [account]).measuringDetail.hasPrefix("Percentages appear once"))
    #expect(WeeklyLimitStatus(measured: false).measuringDetail.hasPrefix("No Claude account could be read"))
}

@Test func statsRangeWeeksOnlyForRangesLongerThanAWeek() throws {
    let now = ISO8601DateFormatter().date(from: "2027-01-15T12:00:00Z")!
    for range in [StatsRange.sixHours, .eightHours, .week] { #expect(range.weeks(now: now, first: now) == nil) }
    #expect(StatsRange.month.weeks(now: now, first: nil) == 30.0 / 7)
    #expect(StatsRange.all.weeks(now: now, first: nil) == nil)
    #expect(StatsRange.all.weeks(now: now, first: now.addingTimeInterval(-21 * 86_400)) == 3)
    #expect(StatsRange.all.weeks(now: now, first: now.addingTimeInterval(-86_400)) == 1)
}

@Test func statsUnitOffersOnlyWhatTheServerKnows() {
    #expect(StatsUnit.weeklyLimit.metrics == [.tokens, .weeklyLimit])
    #expect(StatsUnit.measuring.metrics == [.tokens])
    #expect(StatsUnit.apiCost.metrics == [.tokens, .cost])
    #expect(!StatsUnit.weeklyLimit.topMetrics.contains(.cost))
    #expect(!StatsUnit.measuring.topMetrics.contains(.weeklyPct))
    #expect(!StatsUnit.apiCost.topMetrics.contains(.weeklyPct))
}

@Test func statsUnitResolvesAChoiceTheServerLacks() {
    #expect(StatsUnit.apiCost.resolve(StatsMetric.weeklyLimit) == .cost)
    #expect(StatsUnit.measuring.resolve(StatsMetric.weeklyLimit) == .tokens)
    #expect(StatsUnit.weeklyLimit.resolve(StatsMetric.tokens) == .tokens)
    #expect(StatsUnit.apiCost.resolve(StatsTopMetric.weeklyPct) == .cost)
    #expect(StatsUnit.measuring.resolve(StatsTopMetric.weeklyPct) == .tokens)
    #expect(StatsUnit.weeklyLimit.resolve(StatsTopMetric.duration) == .duration)
}

@Test func statsUnitRunLine() {
    #expect(StatsUnit.weeklyLimit.runLabel == "Limit")
    #expect(StatsUnit.weeklyLimit.runValue(priced) == "3.2% of your weekly limit (estimate)")
    #expect(StatsUnit.weeklyLimit.runValue(agy) == "no percentage")
    #expect(StatsUnit.measuring.runValue(priced) == "measuring your weekly limit")
    #expect(StatsUnit.apiCost.runLabel == "Cost")
    #expect(StatsUnit.apiCost.runValue(priced) == "$64.00 (API-equivalent)")
    #expect(StatsUnit.apiCost.runValue(agy) == "cost unknown")
}

@Test func statsMetricTitlesAndAxis() {
    #expect(StatsMetric.weeklyLimit.chartTitle(per: "day") == "Weekly limit used per day")
    #expect(StatsMetric.tokens.chartTitle(per: "hour") == "Tokens per hour")
    #expect(StatsMetric.weeklyLimit.axisLabel(1.5) == "1.5%")
    #expect(StatsMetric.tokens.axisLabel(1_500_000) == "1.50M")
    #expect(StatsTopMetric.weeklyPct.rawValue == "weekly_pct")
}

@Test func statsAccountLinesSayWhenEachWasRead() {
    var utc = Calendar(identifier: .gregorian)
    utc.timeZone = .gmt
    let now = ISO8601DateFormatter().date(from: "2027-01-15T12:00:00Z")!
    let limit = WeeklyLimitStatus(measured: true, accounts: [
        WeeklyLimitAccount(account: "one@example.com", lastReadAt: now.addingTimeInterval(-3 * 3600)),
        WeeklyLimitAccount(account: "two@example.com", lastReadAt: now.addingTimeInterval(-27 * 3600), estimated: true),
    ])
    #expect(limit.accountLines(now: now, calendar: utc)
            == ["one@example.com · read today 9:00", "two@example.com · read yesterday 9:00 · size estimated"])
}
