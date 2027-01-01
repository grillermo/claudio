import SwiftUI
import Observation
import ClaudioCore

/// State for the list of tasks that used one model in the Statistics screen's selected range.
/// Keeps the same `filters` and `now` snapshot as the Statistics screen, so the total matches
/// the model row's task count even for sliding hour ranges.
@MainActor @Observable
final class ModelTasksModel {
    enum Phase: Equatable {
        case loading
        case loaded
        case unsupported
        case failed(String)
    }

    let filters: StatsFilters
    let now: Date

    private(set) var phase: Phase = .loading
    private(set) var hasLoadedOnce = false
    private(set) var tasks: [StatsTask] = []
    private(set) var total = 0
    private(set) var loadingMore = false

    @ObservationIgnored private var generation = 0

    var hasMore: Bool { tasks.count < total }

    init(filters: StatsFilters, now: Date) {
        self.filters = filters
        self.now = now
    }

    func reload(_ store: InboxStore) async {
        generation += 1
        let gen = generation
        if !hasLoadedOnce { phase = .loading }
        do {
            guard let page = try await store.statsTasks(
                filters, search: nil, limit: StatisticsModel.pageSize, offset: 0,
                allStatuses: true, now: now
            ) else {
                if gen == generation { phase = .unsupported }
                return
            }
            guard gen == generation else { return }
            tasks = page.tasks
            total = page.total
            phase = .loaded
            hasLoadedOnce = true
        } catch is CancellationError {
            if gen == generation, !hasLoadedOnce { phase = .loading }
        } catch let urlError as URLError where urlError.code == .cancelled {
            if gen == generation, !hasLoadedOnce { phase = .loading }
        } catch {
            if gen == generation { phase = .failed(error.localizedDescription) }
        }
    }

    func loadMore(_ store: InboxStore) async {
        guard !loadingMore else { return }
        loadingMore = true
        defer { loadingMore = false }
        let gen = generation
        do {
            guard let page = try await store.statsTasks(
                filters, search: nil, limit: StatisticsModel.pageSize, offset: tasks.count,
                allStatuses: true, now: now
            ), gen == generation else { return }
            let known = Set(tasks.map(\.id))
            tasks += page.tasks.filter { !known.contains($0.id) }
            total = page.total
        } catch is CancellationError {
            return
        } catch let urlError as URLError where urlError.code == .cancelled {
            return
        } catch {
            if gen == generation { phase = .failed(error.localizedDescription) }
        }
    }
}

/// The tasks that used one model in the Statistics screen's active range and filters.
/// Tapping any task opens the per-task run page (`TaskRunView`).
struct ModelTasksView: View {
    @Environment(InboxStore.self) private var store
    let modelName: String
    let unit: StatsUnit
    @State private var model: ModelTasksModel

    init(modelName: String, filters: StatsFilters, now: Date, unit: StatsUnit) {
        self.modelName = modelName
        self.unit = unit
        _model = State(initialValue: ModelTasksModel(filters: filters, now: now))
    }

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
                    Button("Retry") { Task { await model.reload(store) } }
                }
                if model.hasLoadedOnce { rowsSection }
            case .loading:
                if model.hasLoadedOnce { rowsSection } else { Section { ProgressView() } }
            case .loaded:
                rowsSection
            }
        }
        .navigationTitle(modelName)
        #if canImport(UIKit)
        .navigationBarTitleDisplayMode(.inline)
        #endif
        .task { await model.reload(store) }
        .refreshable { await model.reload(store) }
    }

    @ViewBuilder private var rowsSection: some View {
        Section {
            if model.tasks.isEmpty {
                Text("No tasks used this model in this range.").foregroundStyle(.secondary)
            }
            ForEach(model.tasks) { row in
                StatsTaskRow(task: row.task, stats: row.runStats, trailing: unit.headline(row.runStats), unit: unit)
            }
            if model.hasMore {
                Button("Load more (\(model.tasks.count) of \(model.total))") {
                    Task { await model.loadMore(store) }
                }
                .disabled(model.loadingMore)
            }
        }
    }
}
