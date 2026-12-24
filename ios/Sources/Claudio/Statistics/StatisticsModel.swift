import Foundation
import Observation
import ClaudioCore

/// Everything the Statistics screen shows, fetched through the InboxStore. A generation counter
/// drops the answers of a reload that a newer one superseded (filters change faster than the
/// network answers).
@MainActor @Observable
final class StatisticsModel {
    enum Phase: Equatable {
        case loading
        case loaded
        /// The server has no statistics routes (404).
        case unsupported
        case failed(String)
    }

    /// The Statistics screen's page size for the task search.
    static let pageSize = 50
    /// How many recent tasks the context histogram is built from.
    static let histogramSample = 200

    var filters = StatsFilters()
    var metric: StatsMetric = .tokens
    var topMetric: StatsTopMetric = .cost
    var searchText = ""

    private(set) var phase: Phase = .loading
    /// True once a first load finished, so the chips stay up while a later reload runs.
    private(set) var hasLoadedOnce = false
    private(set) var totals = StatsGroup.empty
    private(set) var agentShares: [AgentShare] = []
    private(set) var modelRows: [StatsGroup] = []
    private(set) var series: [StatsSeries] = []
    private(set) var top: [TopTask] = []
    private(set) var tasks: [StatsTask] = []
    private(set) var tasksTotal = 0
    private(set) var peaks: [Int64] = []
    private(set) var peaksTotal = 0
    private(set) var commonWindow: Int64 = 0
    private(set) var projects: [Project] = []
    /// Every model seen so far, so the model chip keeps its options while one model is selected.
    private(set) var knownModels: [String] = []

    @ObservationIgnored private var generation = 0
    @ObservationIgnored private var loadedSearch = ""
    @ObservationIgnored private var projectsApp: String?

    var hasData: Bool { totals.tasks > 0 || !tasks.isEmpty }

    /// Chart segments for the chosen metric.
    var chartPoints: [StatsChartPoint] { StatsAggregation.stackedPoints(series: series, metric: metric) }
    var bins: [ContextBin] { StatsAggregation.contextBins(peaks: peaks) }
    var windowRule: Int64? { StatsAggregation.windowRule(window: commonWindow, bins: bins) }
    var kpis: [KPITile] { StatsAggregation.kpiTiles(totals: totals) }
    var hasMoreTasks: Bool { tasks.count < tasksTotal }

    /// Reloads everything for the current filters and search.
    func reload(_ store: InboxStore) async {
        generation += 1
        let gen = generation
        let filters = filters
        let topMetric = topMetric
        let search = searchText
        do {
            guard let byAgent = try await store.stats(filters, groupBy: .agent),
                  let byModel = try await store.stats(filters, groupBy: .model) else {
                if gen == generation { phase = .unsupported }
                return
            }
            var perModel: [StatsSeries] = []
            for row in byModel.groups {
                guard let key = row.key else { continue }
                var f = filters
                f.model = key
                if let days = try await store.stats(f, groupBy: filters.range.chartGroupBy) {
                    perModel.append(StatsSeries(model: key, groups: days.groups))
                }
            }
            let topRows = try await store.statsTop(filters, metric: topMetric, limit: 20) ?? []
            let sample = try await store.statsTasks(filters, search: nil, limit: Self.histogramSample, offset: 0)
            let page = try await store.statsTasks(filters, search: search, limit: Self.pageSize, offset: 0)
            var appProjects = self.projects
            if let app = filters.app, app != projectsApp {
                appProjects = (try? await store.statsProjects(app: app)) ?? []
            } else if filters.app == nil {
                appProjects = []
            }
            guard gen == generation else { return }
            totals = byAgent.totals
            agentShares = StatsAggregation.agentShares(byAgent.groups)
            modelRows = StatsAggregation.modelRows(byModel.groups)
            knownModels = Array(Set(knownModels).union(byModel.groups.compactMap(\.key))).sorted()
            series = perModel
            top = topRows
            peaks = (sample?.tasks ?? []).map(\.runStats.peakContextTokens)
            peaksTotal = sample?.total ?? 0
            commonWindow = StatsAggregation.commonWindow((sample?.tasks ?? []).map(\.runStats.contextWindow))
            tasks = page?.tasks ?? []
            tasksTotal = page?.total ?? 0
            loadedSearch = search
            projects = appProjects
            projectsApp = filters.app
            phase = .loaded
            hasLoadedOnce = true
        } catch is CancellationError {
            return
        } catch let urlError as URLError where urlError.code == .cancelled {
            return
        } catch {
            if gen == generation { phase = .failed(error.localizedDescription) }
        }
    }

    /// Reloads only the leaderboard (the metric picker changed).
    func reloadTop(_ store: InboxStore) async {
        let gen = generation
        let rows = (try? await store.statsTop(filters, metric: topMetric, limit: 20)) ?? nil
        guard gen == generation, let rows else { return }
        top = rows
    }

    /// Reloads only the task list for the search text, skipping a search it already shows.
    func reloadTasks(_ store: InboxStore) async {
        let search = searchText.trimmingCharacters(in: .whitespacesAndNewlines)
        guard search != loadedSearch else { return }
        let gen = generation
        do {
            guard let page = try await store.statsTasks(filters, search: search, limit: Self.pageSize, offset: 0),
                  gen == generation, search == searchText.trimmingCharacters(in: .whitespacesAndNewlines) else { return }
            tasks = page.tasks
            tasksTotal = page.total
            loadedSearch = search
        } catch {
            if gen == generation { phase = .failed(error.localizedDescription) }
        }
    }

    /// Appends the next page of the task list.
    func loadMoreTasks(_ store: InboxStore) async {
        let gen = generation
        let search = loadedSearch
        guard let page = try? await store.statsTasks(filters, search: search, limit: Self.pageSize, offset: tasks.count),
              gen == generation, search == loadedSearch else { return }
        let known = Set(tasks.map(\.id))
        tasks += page.tasks.filter { !known.contains($0.id) }
        tasksTotal = page.total
    }

    /// Clears the project chip (used when the app chip changes).
    func selectApp(_ app: String?) {
        filters.selectApp(app)
    }
}
