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
    var topMetric: StatsTopMetric = .weeklyPct
    var searchText = ""

    private(set) var phase: Phase = .loading
    /// True once a first load finished, so the chips stay up while a later reload runs.
    private(set) var hasLoadedOnce = false
    private(set) var totals = StatsGroup.empty
    private(set) var weeklyLimit: WeeklyLimitStatus?
    private(set) var agentShares: [AgentShare] = []
    private(set) var modelRows: [StatsGroup] = []
    private(set) var series: [StatsSeries] = []
    /// What the loops used; nil hides the Loops section.
    private(set) var loopStats: StatsLoopsResponse?
    private(set) var loopSeries: [StatsSeries] = []
    /// Fixed label domain for the Loops chart so each loop keeps its colour across filters.
    private(set) var loopChartLabels: [String] = []
    /// The range `series` was fetched for; `filters.range` is already the new one during a reload.
    private(set) var chartRange = StatsFilters().range
    /// The filters of the loaded reload, so model drill-down matches the rows on screen.
    private(set) var loadedFilters = StatsFilters()
    /// The clock reading of the loaded reload. Follow-up requests (search, more tasks, another
    /// leaderboard metric, model drill-down) reuse it, so they cover the same window as the rest of the screen.
    private(set) var loadedNow = Date()
    private(set) var top: [TopTask] = []
    private(set) var tasks: [StatsTask] = []
    private(set) var tasksTotal = 0
    private(set) var peaks: [Int64] = []
    private(set) var peaksTotal = 0
    private(set) var commonWindow: Int64 = 0
    private(set) var projects: [Project] = []
    /// Every model seen so far, so the model chip keeps its options while one model is selected.
    private(set) var knownModels: [String] = []
    /// Every loop seen so far, by name, so the loop chip keeps its options while one is selected.
    private(set) var knownLoops: [StatsLoop] = []

    @ObservationIgnored private var generation = 0
    @ObservationIgnored private var topGeneration = 0
    @ObservationIgnored private var loadedTopMetric: StatsTopMetric?
    @ObservationIgnored private var loadedSearch = ""
    @ObservationIgnored private var loadingMore = false
    @ObservationIgnored private var projectsApp: String?

    var hasData: Bool { totals.tasks > 0 || !tasks.isEmpty }

    /// Chart segments for the chosen metric.
    var chartPoints: [StatsChartPoint] { StatsAggregation.stackedPoints(series: series, metric: metric) }
    var loopChartPoints: [StatsChartPoint] { StatsAggregation.stackedPoints(series: loopSeries, metric: metric) }
    var chartDomain: ClosedRange<Date>? { chartRange.chartDomain(now: loadedNow) }
    var bins: [ContextBin] { StatsAggregation.contextBins(peaks: peaks) }
    var windowRule: Int64? { StatsAggregation.windowRule(window: commonWindow, bins: bins) }
    var unit: StatsUnit { StatsUnit(weeklyLimit) }
    var weeks: Double? { chartRange.weeks(now: loadedNow, first: StatsAggregation.firstBar(series)) }
    var kpis: [KPITile] { StatsAggregation.kpiTiles(totals: totals, unit: unit, weeks: weeks) }
    var hasMoreTasks: Bool { tasks.count < tasksTotal }

    /// Reloads everything for the current filters and search.
    func reload(_ store: InboxStore) async {
        generation += 1
        let gen = generation
        let filters = filters
        let search = trimmedSearch
        // One clock reading for every call, so the windows of the requests agree.
        let now = Date()
        do {
            guard let byAgent = try await store.stats(filters, groupBy: .agent, now: now),
                  let byModel = try await store.stats(filters, groupBy: .model, now: now) else {
                if gen == generation { phase = .unsupported }
                return
            }
            let unit = StatsUnit(byAgent.weeklyLimit)
            if unit == .apiCost, filters.loop != nil {
                // An older server ignores the loop filter and has no chip to clear it with. Dropping
                // it changes `filters`, which starts the right reload.
                if gen == generation {
                    loopStats = nil
                    loopSeries = []
                    loopChartLabels = []
                    knownLoops = []
                    self.filters.loop = nil
                }
                return
            }
            let topMetric = unit.resolve(self.topMetric)
            let chartGroupBy = filters.range.chartGroupBy
            let modelRequests = byModel.groups.compactMap(\.key).map {
                (label: $0, filters: filters.forModel($0))
            }
            async let perModel = Self.fetchSeries(store, modelRequests, groupBy: chartGroupBy, now: now)
            async let loopsAnswer: StatsLoopsResponse? = unit == .apiCost ? nil : store.statsLoops(filters, now: now)
            async let topRows = store.statsTop(filters, metric: topMetric, limit: 20, now: now)
            async let sample = store.statsTasks(filters, search: nil, limit: Self.histogramSample, offset: 0, now: now)
            async let page = store.statsTasks(filters, search: search, limit: Self.pageSize, offset: 0, now: now)
            let loopsResult = try await loopsAnswer
            let mergedLoops = StatsLoopDisplay.known(self.knownLoops, adding: loopsResult, unit: unit)
            let loopLabels = StatsLoopDisplay.labels(mergedLoops)
            let chartLabels = mergedLoops.sorted { $0.id < $1.id }.map { loopLabels[$0.id] ?? $0.name }
            let perLoop = try await Self.fetchSeries(store, StatsLoopDisplay.charted(loopsResult?.loops ?? []).map {
                (label: loopLabels[$0.id] ?? $0.name, filters: filters.forLoop($0.id))
            }, groupBy: chartGroupBy, now: now)
            let perModelResult = try await perModel
            let topResult = try await topRows ?? []
            let sampleResult = try await sample
            let pageResult = try await page
            var appProjects = self.projects
            if let app = filters.app, app != projectsApp {
                appProjects = (try? await store.statsProjects(app: app)) ?? []
            } else if filters.app == nil {
                appProjects = []
            }
            guard gen == generation else { return }
            topGeneration += 1
            let resolvedTop = unit.resolve(self.topMetric)
            totals = byAgent.totals
            weeklyLimit = byAgent.weeklyLimit
            metric = unit.resolve(metric)
            agentShares = StatsAggregation.agentShares(byAgent.groups)
            modelRows = StatsAggregation.modelRows(byModel.groups)
            knownModels = Array(Set(knownModels).union(byModel.groups.compactMap(\.key))).sorted()
            series = perModelResult
            loopStats = StatsLoopDisplay.section(loopsResult, unit: unit)
            loopSeries = perLoop
            loopChartLabels = chartLabels
            knownLoops = mergedLoops
            chartRange = filters.range
            loadedFilters = filters
            loadedNow = now
            if resolvedTop == topMetric {
                top = topResult
                loadedTopMetric = topMetric
            } else {
                loadedTopMetric = nil
            }
            self.topMetric = resolvedTop
            peaks = (sampleResult?.tasks ?? []).map(\.runStats.peakContextTokens)
            peaksTotal = sampleResult?.total ?? 0
            commonWindow = StatsAggregation.commonWindow((sampleResult?.tasks ?? []).map(\.runStats.contextWindow))
            // A newer search may have loaded its own page while this reload ran; keep that one.
            if search == trimmedSearch {
                tasks = pageResult?.tasks ?? []
                tasksTotal = pageResult?.total ?? 0
                loadedSearch = search
            }
            projects = appProjects
            projectsApp = filters.app
            phase = .loaded
            hasLoadedOnce = true
            if resolvedTop != topMetric {
                await reloadTop(store)
            }
        } catch is CancellationError {
            cancelled(gen)
        } catch let urlError as URLError where urlError.code == .cancelled {
            cancelled(gen)
        } catch {
            if gen == generation { phase = .failed(error.localizedDescription) }
        }
    }

    /// The bars of each model or loop, one request each, in the order given.
    private static func fetchSeries(_ store: InboxStore, _ requests: [(label: String, filters: StatsFilters)],
                                    groupBy: StatsGroupBy, now: Date) async throws -> [StatsSeries] {
        try await withThrowingTaskGroup(of: (Int, StatsSeries?).self) { group in
            for (index, request) in requests.enumerated() {
                group.addTask {
                    let bars = try await store.stats(request.filters, groupBy: groupBy, now: now)
                    return (index, bars.map { StatsSeries(label: request.label, groups: $0.groups) })
                }
            }
            var found: [(Int, StatsSeries)] = []
            for try await (index, item) in group {
                if let item { found.append((index, item)) }
            }
            return found.sorted { $0.0 < $1.0 }.map(\.1)
        }
    }

    /// A cancelled reload is not an error. If it was the newest one and nothing ever loaded, the
    /// screen is still on its spinner: that is the truthful state, and the view's `.task` runs
    /// again when it reappears, so the spinner is not stuck. A newer reload owns the phase otherwise.
    private func cancelled(_ gen: Int) {
        if gen == generation, !hasLoadedOnce { phase = .loading }
    }

    private var trimmedSearch: String { searchText.trimmingCharacters(in: .whitespacesAndNewlines) }

    /// Reloads only the leaderboard (the metric picker changed).
    func reloadTop(_ store: InboxStore) async {
        let wanted = unit.resolve(topMetric)
        guard hasLoadedOnce, wanted != loadedTopMetric else { return }
        let gen = generation
        topGeneration += 1
        let topGen = topGeneration
        let rows = (try? await store.statsTop(loadedFilters, metric: wanted, limit: 20, now: loadedNow)) ?? nil
        guard gen == generation, topGen == topGeneration, unit.resolve(topMetric) == wanted, let rows else { return }
        top = rows
        loadedTopMetric = wanted
    }

    /// Reloads only the task list for the search text, skipping a search it already shows.
    func reloadTasks(_ store: InboxStore) async {
        let search = trimmedSearch
        guard search != loadedSearch else { return }
        let gen = generation
        do {
            guard let page = try await store.statsTasks(filters, search: search, limit: Self.pageSize, offset: 0, now: loadedNow),
                  gen == generation, search == trimmedSearch else { return }
            tasks = page.tasks
            tasksTotal = page.total
            loadedSearch = search
        } catch {
            if gen == generation { phase = .failed(error.localizedDescription) }
        }
    }

    /// Appends the next page of the task list.
    func loadMoreTasks(_ store: InboxStore) async {
        guard !loadingMore else { return }
        loadingMore = true
        defer { loadingMore = false }
        let gen = generation
        let search = loadedSearch
        guard let page = try? await store.statsTasks(filters, search: search, limit: Self.pageSize, offset: tasks.count, now: loadedNow),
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
