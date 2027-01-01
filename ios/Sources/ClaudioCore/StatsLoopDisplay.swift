import Foundation

/// One line of "Where it went" on a loop's page.
public struct StatsLoopPartRow: Hashable, Sendable, Identifiable {
    public var id: StatsLoopPart
    public var title: String
    public var usage: StatsGroup
}

/// The texts of the Loops section and of its two pages.
public enum StatsLoopDisplay {
    /// What the Loops section draws; nil hides it: an older server (`response` is nil or the unit is
    /// API cost), or no loops and no loop usage.
    public static func section(_ response: StatsLoopsResponse?, unit: StatsUnit) -> StatsLoopsResponse? {
        guard unit != .apiCost, let response, !response.loops.isEmpty else { return nil }
        return response
    }

    /// The loops with bars in the chart, by id so a loop keeps its colour when the ranking changes.
    public static func charted(_ loops: [StatsLoop]) -> [StatsLoop] {
        loops.filter { $0.runs > 0 }.sorted { $0.id < $1.id }
    }

    /// The options of the Loop chip: every loop seen so far, by name, so they stay while one is
    /// picked. Empty hides the chip, as with an older server.
    public static func known(_ known: [StatsLoop], adding response: StatsLoopsResponse?, unit: StatsUnit) -> [StatsLoop] {
        guard unit != .apiCost else { return [] }
        return Dictionary((known + (response?.loops ?? [])).map { ($0.id, $0) }, uniquingKeysWith: { _, new in new })
            .values.sorted { ($0.name, $0.id) < ($1.name, $1.id) }
    }

    public static func runs(_ n: Int) -> String { n == 1 ? "1 run" : "\(n) runs" }
    public static func tasks(_ n: Int) -> String { n == 1 ? "1 task" : "\(n) tasks" }

    /// "3.7% of your weekly limit", or the tokens when there is no percentage.
    public static func totalTitle(_ totals: StatsLoopTotals, unit: StatsUnit) -> String {
        guard unit == .weeklyLimit, let pct = totals.weeklyPct else { return unit.headline(totals) }
        return "\(StatsFormat.percent(pct)) of your weekly limit"
    }

    /// "21.6M tokens · 9 runs · 0.86% per week". Leaves the tokens out when the title shows them.
    public static func totalDetail(_ totals: StatsLoopTotals, unit: StatsUnit, weeks: Double?) -> String {
        var parts = tokensUnlessHeadline(totals, unit: unit) + [runs(totals.runs)]
        if unit == .weeklyLimit, let weeks, let pct = totals.weeklyPct {
            parts.append("\(StatsFormat.percent(pct / weeks)) per week")
        }
        return parts.joined(separator: " · ")
    }

    /// "7 runs · 18.7M tokens · 0.46% per run".
    public static func loopDetail(_ loop: StatsLoop, unit: StatsUnit) -> String {
        guard let average = averagePerRun(loop.totals, unit: unit) else { return "No runs in this range" }
        return ([runs(loop.runs)] + tokensUnlessHeadline(loop, unit: unit) + ["\(average) per run"]).joined(separator: " · ")
    }

    /// The average of whatever the headline shows; nil without runs.
    public static func averagePerRun(_ totals: StatsLoopTotals, unit: StatsUnit) -> String? {
        guard totals.runs > 0 else { return nil }
        let n = Double(totals.runs)
        return unit.headline(StatsLoopTotals(totalTokens: Int64(Double(totals.totalTokens) / n),
                                             costUsd: totals.costUsd.map { $0 / n },
                                             weeklyPct: totals.weeklyPct.map { $0 / n }))
    }

    /// "Deleted", "Paused" or nothing.
    public static func badge(_ loop: StatsLoop) -> String? {
        loop.deleted ? "Deleted" : loop.enabled ? nil : "Paused"
    }

    /// The tiles of a loop's page.
    public static func tiles(_ totals: StatsLoopTotals, unit: StatsUnit, weeks: Double?) -> [KPITile] {
        var tiles = StatsAggregation.unitTiles(totals, unit: unit, weeks: weeks) + [
            KPITile(id: "tokens", title: "Total tokens", value: StatsFormat.tokens(totals.totalTokens)),
            KPITile(id: "runs", title: "Runs", value: String(totals.runs)),
        ]
        if let average = averagePerRun(totals, unit: unit) {
            tiles.append(KPITile(id: "average", title: "Average per run", value: average))
        }
        return tiles
    }

    /// The `group_by=loop_part` groups in reading order; parts with no usage are left out.
    public static func partRows(_ groups: [StatsGroup]) -> [StatsLoopPartRow] {
        StatsLoopPart.allCases.compactMap { part in
            groups.first { $0.key == part.rawValue }.map { StatsLoopPartRow(id: part, title: partTitle(part), usage: $0) }
        }
    }

    private static func partTitle(_ part: StatsLoopPart) -> String {
        switch part {
        case .run: "Runs: finding what to do"
        case .created: "Tasks they created"
        case .followUp: "Follow-ups"
        case .planning: "Planning"
        }
    }

    /// "Today 9:00", with what an event was about or that it was started by hand.
    public static func runTitle(_ run: StatsLoopRun, now: Date = .now, calendar: Calendar = .current) -> String {
        var parts = [LoopDisplay.dateTimeLabel(run.startedAt, now: now, calendar: calendar)]
        if let subject = run.subject, !subject.isEmpty { parts.append(subject) }
        if run.cause == "manual" { parts.append("Manual") }
        return parts.joined(separator: " · ")
    }

    /// "3 tasks · 3.40M tokens".
    public static func runDetail(_ run: StatsLoopRun, unit: StatsUnit) -> String {
        ([tasks(run.tasksCount)] + tokensUnlessHeadline(run, unit: unit)).joined(separator: " · ")
    }

    /// "Follow-up · readitsoon · 1.20M tokens".
    public static func taskDetail(_ task: StatsLoopTask, unit: StatsUnit) -> String {
        let part: String? = switch StatsLoopPart(rawValue: task.loopPart) {
        case .run: "The run"
        case .created: "Created"
        case .followUp: "Follow-up"
        case .planning, nil: nil
        }
        return ([part, task.task.app].compactMap { $0 }.filter { !$0.isEmpty } + tokensUnlessHeadline(task, unit: unit))
            .joined(separator: " · ")
    }

    /// "2 passes · 117k tokens".
    public static func planningDetail(_ planning: StatsLoopPlanning, unit: StatsUnit) -> String {
        ([planning.passes == 1 ? "1 pass" : "\(planning.passes) passes"] + tokensUnlessHeadline(planning, unit: unit))
            .joined(separator: " · ")
    }

    /// A name per loop for the chart and the chip. A deleted loop says so, and loops that would
    /// still read the same get their id.
    public static func labels(_ loops: [StatsLoop]) -> [Int64: String] {
        func plain(_ loop: StatsLoop) -> String { loop.deleted ? "\(loop.name) (deleted)" : loop.name }
        let counts = Dictionary(loops.map { (plain($0), 1) }, uniquingKeysWith: +)
        return Dictionary(loops.map { ($0.id, counts[plain($0)] == 1 ? plain($0) : "\(plain($0)) #\($0.id)") },
                          uniquingKeysWith: { first, _ in first })
    }

    private static func tokensUnlessHeadline(_ usage: some StatsUsage, unit: StatsUnit) -> [String] {
        let tokens = StatsUnit.tokens(usage)
        return unit.headline(usage) == tokens ? [] : [tokens]
    }
}
