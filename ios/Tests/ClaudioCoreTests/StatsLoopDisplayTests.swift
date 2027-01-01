import Foundation
import Testing
import ClaudioCore

private let updates = StatsLoop(id: 1, slug: "app-updates", name: "App updates", runs: 7, tasks: 22,
                                totalTokens: 18_700_000, costUsd: 64, weeklyPct: 3.2)
private let sentry = StatsLoop(id: 2, slug: "sentry", name: "Sentry investigations", enabled: false, runs: 2, tasks: 2,
                               tasksWithoutPct: 2, totalTokens: 2_900_000)
private let all = StatsLoopTotals(runs: 9, tasks: 24, totalTokens: 21_600_000, costUsd: 74, weeklyPct: 3.7)
private let now = ISO8601DateFormatter().date(from: "2027-01-15T12:00:00Z")!
private var utc: Calendar {
    var c = Calendar(identifier: .gregorian)
    c.timeZone = .gmt
    return c
}

private let measured = WeeklyLimitStatus(measured: true)

@Test func statsLoopsSectionIsHiddenWithNoLoopsOrAnOlderServer() {
    let response = StatsLoopsResponse(totals: all, loops: [updates, sentry], weeklyLimit: measured)
    #expect(StatsLoopDisplay.section(response, unit: .weeklyLimit) == response)
    #expect(StatsLoopDisplay.section(response, unit: .measuring) == response)
    #expect(StatsLoopDisplay.section(StatsLoopsResponse(weeklyLimit: measured), unit: .weeklyLimit) == nil)
    #expect(StatsLoopDisplay.section(nil, unit: .weeklyLimit) == nil)
    #expect(StatsLoopDisplay.section(nil, unit: .apiCost) == nil)
}

@Test func statsLoopsSectionStaysWithLoopsThatUsedNothing() {
    let idle = StatsLoop(id: 3, slug: "x", name: "X")
    #expect(StatsLoopDisplay.section(StatsLoopsResponse(loops: [idle], weeklyLimit: measured), unit: .weeklyLimit)?.loops == [idle])
    #expect(StatsLoopDisplay.charted([idle, sentry, updates]) == [updates, sentry])
}

@Test func statsLoopChipKeepsItsOptionsUntilAnOlderServerAnswers() {
    let onlySentry = StatsLoopsResponse(loops: [sentry], weeklyLimit: measured)
    let known = StatsLoopDisplay.known([updates], adding: onlySentry, unit: .weeklyLimit)
    #expect(known == [updates, sentry])
    #expect(StatsLoopDisplay.known(known, adding: nil, unit: .weeklyLimit) == known)
    #expect(StatsLoopDisplay.known(known, adding: nil, unit: .apiCost).isEmpty)
}

@Test func statsLoopTotalMatchesTheMockup() {
    #expect(StatsLoopDisplay.totalTitle(all, unit: .weeklyLimit) == "3.7% of your weekly limit")
    #expect(StatsLoopDisplay.totalDetail(all, unit: .weeklyLimit, weeks: nil) == "21.6M tokens · 9 runs")
    #expect(StatsLoopDisplay.totalDetail(all, unit: .weeklyLimit, weeks: 30.0 / 7) == "21.6M tokens · 9 runs · 0.86% per week")
}

@Test func statsLoopTotalWhileMeasuringShowsTokensOnce() {
    #expect(StatsLoopDisplay.totalTitle(all, unit: .measuring) == "21.6M tokens")
    #expect(StatsLoopDisplay.totalDetail(all, unit: .measuring, weeks: 4) == "9 runs")
}

@Test func statsLoopRowDetail() {
    #expect(StatsLoopDisplay.loopDetail(updates, unit: .weeklyLimit) == "7 runs · 18.7M tokens · 0.46% per run")
    #expect(StatsLoopDisplay.loopDetail(updates, unit: .measuring) == "7 runs · 2.67M tokens per run")
    #expect(StatsLoopDisplay.loopDetail(StatsLoop(id: 3, slug: "x", name: "X"), unit: .weeklyLimit) == "No runs in this range")
}

@Test func statsLoopWithNoPercentageShowsTokensNotZero() {
    #expect(StatsUnit.weeklyLimit.headline(sentry) == "2.90M tokens")
    #expect(StatsLoopDisplay.loopDetail(sentry, unit: .weeklyLimit) == "2 runs · 1.45M tokens per run")
    #expect(StatsLoopDisplay.totalTitle(sentry.totals, unit: .weeklyLimit) == "2.90M tokens")
}

@Test func statsLoopBadges() {
    #expect(StatsLoopDisplay.badge(updates) == nil)
    #expect(StatsLoopDisplay.badge(sentry) == "Paused")
    #expect(StatsLoopDisplay.badge(StatsLoop(id: 3, slug: "x", name: "X", enabled: false, deleted: true)) == "Deleted")
}

@Test func statsLoopTiles() {
    let week = StatsLoopDisplay.tiles(updates.totals, unit: .weeklyLimit, weeks: nil)
    #expect(week.map(\.title) == ["Of your weekly limit", "Total tokens", "Runs", "Average per run"])
    #expect(week.map(\.value) == ["3.2%", "18.7M", "7", "0.46%"])
    #expect(StatsLoopDisplay.tiles(updates.totals, unit: .weeklyLimit, weeks: 4).map(\.id)
            == ["weekly", "weekly_average", "tokens", "runs", "average"])
    #expect(StatsLoopDisplay.tiles(updates.totals, unit: .measuring, weeks: nil).map(\.id) == ["tokens", "runs", "average"])
    #expect(StatsLoopDisplay.tiles(.empty, unit: .weeklyLimit, weeks: nil).map(\.value) == ["–", "0", "0"])
}

@Test func statsLoopPartRowsFollowTheReadingOrder() {
    let rows = StatsLoopDisplay.partRows([
        StatsGroup(key: "planning", weeklyPct: 0.1), StatsGroup(key: "created", weeklyPct: 1.7),
        StatsGroup(key: "run", weeklyPct: 1.2), StatsGroup(key: "something-new"),
    ])
    #expect(rows.map(\.id) == [.run, .created, .planning])
    #expect(rows.map(\.title) == ["Runs: finding what to do", "Tasks they created", "Planning"])
}

@Test func statsLoopRunTitleAndDetail() {
    let today = ISO8601DateFormatter().date(from: "2027-01-15T09:00:00Z")!
    let run = StatsLoopRun(id: 1, cause: "schedule", startedAt: today, tasksCount: 3, totalTokens: 3_400_000, weeklyPct: 0.58)
    #expect(StatsLoopDisplay.runTitle(run, now: now, calendar: utc) == "Today 9:00")
    #expect(StatsLoopDisplay.runDetail(run, unit: .weeklyLimit) == "3 tasks · 3.40M tokens")
    #expect(StatsLoopDisplay.runDetail(run, unit: .measuring) == "3 tasks")
    let event = StatsLoopRun(id: 2, cause: "event", subject: "7922990008", startedAt: today.addingTimeInterval(-86_400), tasksCount: 1)
    #expect(StatsLoopDisplay.runTitle(event, now: now, calendar: utc) == "Yesterday 9:00 · 7922990008")
    let manual = StatsLoopRun(id: 3, cause: "manual", subject: "", startedAt: today)
    #expect(StatsLoopDisplay.runTitle(manual, now: now, calendar: utc) == "Today 9:00 · Manual")
}

@Test func statsLoopTaskAndPlanningDetail() {
    let task = StatsLoopTask(task: StatsTaskRef(id: 4, title: "Update", app: "readitsoon"), loopPart: "follow_up",
                             totalTokens: 1_200_000, weeklyPct: 0.2)
    #expect(StatsLoopDisplay.taskDetail(task, unit: .weeklyLimit) == "Follow-up · readitsoon · 1.20M tokens")
    var unknown = task
    unknown.loopPart = "something-new"
    #expect(StatsLoopDisplay.taskDetail(unknown, unit: .measuring) == "readitsoon")
    #expect(StatsLoopDisplay.planningDetail(StatsLoopPlanning(passes: 1, totalTokens: 117_000, weeklyPct: 0.02), unit: .weeklyLimit)
            == "1 pass · 117k tokens")
}

@Test func statsLoopLabelsAreUnique() {
    let loops = [updates, StatsLoop(id: 5, slug: "old", name: "App updates", deleted: true),
                 StatsLoop(id: 6, slug: "a", name: "Same"), StatsLoop(id: 7, slug: "b", name: "Same")]
    #expect(StatsLoopDisplay.labels(loops) == [1: "App updates", 5: "App updates (deleted)", 6: "Same #6", 7: "Same #7"])
}

@Test func statsRangeLongTitles() {
    #expect(StatsRange.allCases.map(\.longTitle) == ["Last 6 hours", "Last 8 hours", "Last 7 days", "Last 30 days", "All time"])
}
