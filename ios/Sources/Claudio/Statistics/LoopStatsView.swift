import SwiftUI
import ClaudioCore

/// What one loop used: its totals, where they went and every run (spec 7.1, stats-loop.png).
struct LoopStatsView: View {
    @Environment(InboxStore.self) private var store
    /// Set for the ranges longer than a week, as on the Statistics screen.
    let weeks: Double?
    @State private var model: LoopStatsModel

    init(loop: StatsLoop, unit: StatsUnit, filters: StatsFilters, now: Date, weeks: Double?) {
        self.weeks = weeks
        _model = State(initialValue: LoopStatsModel(loop: loop, unit: unit, filters: filters, now: now))
    }

    var body: some View {
        List {
            if case .failed(let message) = model.phase {
                Section {
                    Label(message, systemImage: "exclamationmark.triangle").foregroundStyle(.red)
                    Button("Retry") { Task { await model.reload(store) } }
                }
            }
            Section {
                StatisticsKPIGrid(tiles: StatsLoopDisplay.tiles(model.loop.totals, unit: model.unit, weeks: weeks))
            } header: {
                Text([model.filters.range.longTitle, StatsLoopDisplay.badge(model.loop)].compactMap { $0 }.joined(separator: " · "))
            } footer: {
                if let note = model.unit.missingNote(model.loop.tasksWithoutPct) { Text(note) }
            }
            if model.phase == .loading { Section { ProgressView() } }
            if !model.parts.isEmpty {
                Section("Where it went") {
                    ForEach(model.parts) { part in
                        HStack {
                            Text(part.title)
                            Spacer()
                            Text(model.unit.headline(part.usage)).foregroundStyle(.secondary).monospacedDigit()
                        }
                        .font(.subheadline)
                    }
                }
            }
            if model.phase != .loading { runsSection }
        }
        .navigationTitle(model.loop.name)
        .task { await model.reload(store) }
        .refreshable { await model.reload(store) }
    }

    private var runsSection: some View {
        Section("Runs") {
            if model.runs.isEmpty {
                Text("No runs in this range.").foregroundStyle(.secondary)
            }
            ForEach(model.runs) { run in
                NavigationLink {
                    LoopRunStatsView(run: run, unit: model.unit)
                } label: {
                    HStack {
                        StatsUsageRow(title: StatsLoopDisplay.runTitle(run), detail: StatsLoopDisplay.runDetail(run, unit: model.unit),
                                      value: model.unit.headline(run))
                        MacRowChevron()
                    }
                    .contentShape(Rectangle())
                }
            }
            if model.hasMore {
                Button("Load more (\(model.runs.count) of \(model.total))") {
                    Task { await model.loadMore(store) }
                }
                .disabled(model.loadingMore)
            }
        }
    }
}
