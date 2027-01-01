import SwiftUI
import ClaudioCore

/// What the loops used (spec 7.1, stats.png): the total, the bars stacked by loop, and a row per
/// loop. `StatsLoopDisplay.section` decides whether it is shown.
struct LoopsStatsSection: View {
    var model: StatisticsModel
    var stats: StatsLoopsResponse

    var body: some View {
        Section {
            if stats.totals.runs > 0 {
                VStack(alignment: .leading, spacing: 2) {
                    Text(StatsLoopDisplay.totalTitle(stats.totals, unit: model.unit)).font(.headline)
                    Text(StatsLoopDisplay.totalDetail(stats.totals, unit: model.unit, weeks: model.weeks))
                        .font(.subheadline).foregroundStyle(.secondary)
                    if model.unit == .measuring {
                        Text("Measuring your weekly limit").font(.caption).foregroundStyle(.secondary)
                    }
                    if let note = model.unit.missingNote(stats.totals.tasksWithoutPct) {
                        Text(note).font(.caption).foregroundStyle(.secondary)
                    }
                }
                .monospacedDigit()
                if !model.loopChartPoints.isEmpty {
                    VStack(alignment: .leading, spacing: 8) {
                        Text(model.metric.chartTitle(per: model.chartRange.chartUnitName))
                            .font(.subheadline).foregroundStyle(.secondary)
                        UsageBarChart(points: model.loopChartPoints, metric: model.metric, range: model.chartRange,
                                      domain: model.chartDomain, seriesName: "Loop", labels: model.loopChartLabels)
                    }
                } else if model.metric == .weeklyLimit && stats.totals.totalTokens > 0 {
                    Text("Nothing in this range has a percentage.").foregroundStyle(.secondary)
                }
            }
            ForEach(stats.loops) { loop in
                NavigationLink {
                    LoopStatsView(loop: loop, unit: model.unit, filters: model.loadedFilters, now: model.loadedNow, weeks: model.weeks)
                } label: {
                    HStack {
                        StatsUsageRow(title: loop.name, detail: StatsLoopDisplay.loopDetail(loop, unit: model.unit),
                                      value: loop.runs > 0 ? model.unit.headline(loop) : "", badge: StatsLoopDisplay.badge(loop))
                        MacRowChevron()
                    }
                    .contentShape(Rectangle())
                }
            }
        } header: {
            Text("Loops")
        } footer: {
            Text((model.unit == .weeklyLimit ? "Estimate. 100% is one week of all your Claude accounts. " : "")
                 + "Includes the tasks each loop created, their follow-ups and planning.")
        }
    }
}
