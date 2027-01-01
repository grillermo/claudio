import SwiftUI
import ClaudioCore

/// The Statistics screen (spec §8): every view of the run data lives here and nowhere else (D9).
/// Refetches on appear, on pull-to-refresh and when a chip, the range or the search text changes.
struct StatisticsView: View {
    @Environment(InboxStore.self) private var store
    @State private var model = StatisticsModel()

    var body: some View {
        List {
            switch model.phase {
            case .unsupported:
                Section {
                    Text("This server has no statistics yet. Update claudio-server.")
                        .foregroundStyle(.secondary)
                }
            case .failed(let message):
                Section {
                    Label(message, systemImage: "exclamationmark.triangle").foregroundStyle(.red)
                }
                if model.hasLoadedOnce { content }
            case .loading:
                if model.hasLoadedOnce { content } else { Section { ProgressView() } }
            case .loaded:
                content
            }
        }
        .navigationTitle("Statistics")
        .searchable(text: $model.searchText, prompt: "Search finished tasks")
        .task { await model.reload(store) }
        .refreshable { await model.reload(store) }
        .onChange(of: model.filters) { Task { await model.reload(store) } }
        .task(id: model.searchText) {
            try? await Task.sleep(for: .milliseconds(300))
            guard !Task.isCancelled else { return }
            await model.reloadTasks(store)
        }
    }

    @ViewBuilder private var content: some View {
        Section { StatisticsFilterBar(model: model) }
        Section {
            StatisticsKPIGrid(tiles: model.kpis)
            if model.unit == .measuring, let limit = model.weeklyLimit { MeasuringLimitRow(limit: limit) }
        }
        UsageChartSection(model: model)
        if let loops = model.loopStats { LoopsStatsSection(model: model, stats: loops) }
        AgentSplitSection(shares: model.agentShares)
        ModelTableSection(rows: model.modelRows, filters: model.loadedFilters, now: model.loadedNow, unit: model.unit)
        ContextHistogramSection(bins: model.bins, rule: model.windowRule, window: model.commonWindow,
                                sampled: model.peaks.count, total: model.peaksTotal)
        LeaderboardSection(model: model)
        TaskSearchSection(model: model)
        EstimateNoteSection(unit: model.unit, limit: model.weeklyLimit, tasksWithoutPct: model.totals.tasksWithoutPct)
    }
}
